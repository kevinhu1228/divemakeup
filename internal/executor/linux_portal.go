//go:build linux

package executor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/web-casa/divemakeup/internal/domain"
)

const (
	portalBusName         = "org.freedesktop.portal.Desktop"
	portalObjectPath      = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	portalRemoteDesktopIf = "org.freedesktop.portal.RemoteDesktop"
	portalScreenCastIf    = "org.freedesktop.portal.ScreenCast"
	portalRequestIf       = "org.freedesktop.portal.Request"
	portalSessionIf       = "org.freedesktop.portal.Session"

	portalDeviceKeyboard     uint32 = 1
	portalDevicePointer      uint32 = 2
	portalSourceMonitor      uint32 = 1
	portalPersistPermanent   uint32 = 2
	maxRemoteDesktopTokenLen        = 4096
)

var (
	errPortalStaleToken     = errors.New("executor: portal remotedesktop rejected stale restore_token")
	errInvalidPortalTokPath = errors.New("executor: invalid or symlinked remotedesktop restore_token path")
)

type portalRemoteStream struct {
	nodeID uint32
	x, y   int32
	w, h   int32
	hasPos bool
	hasSz  bool
}

type remoteDesktopTokenStore struct {
	load  func() (string, error)
	save  func(token string) error
	clear func() error
}

func defaultRemoteDesktopTokenPath() (string, error) {
	cfgDir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(cfgDir) == "" {
		return "", errInvalidPortalTokPath
	}
	return filepath.Join(cfgDir, "divemakeup", "remotedesktop_restore_token"), nil
}

func checkRemoteTokenNoSymlink(path string) error {
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return errInvalidPortalTokPath
	}
	if dfi, err := os.Lstat(filepath.Dir(path)); err == nil && dfi.Mode()&os.ModeSymlink != 0 {
		return errInvalidPortalTokPath
	}
	return nil
}

func loadRemoteDesktopToken(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errInvalidPortalTokPath
	}
	if err := checkRemoteTokenNoSymlink(path); err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return "", errInvalidPortalTokPath
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxRemoteDesktopTokenLen+1))
	if err != nil {
		return "", err
	}
	if len(raw) > maxRemoteDesktopTokenLen {
		return "", errInvalidPortalTokPath
	}
	return strings.TrimSpace(string(raw)), nil
}

func saveRemoteDesktopToken(path, token string) error {
	path = strings.TrimSpace(path)
	token = strings.TrimSpace(token)
	if path == "" || token == "" || len(token) > maxRemoteDesktopTokenLen {
		return errInvalidPortalTokPath
	}
	if err := checkRemoteTokenNoSymlink(path); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := checkRemoteTokenNoSymlink(path); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".rd-token-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.WriteString(token); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	if df, err := os.Open(dir); err == nil {
		_ = df.Sync()
		_ = df.Close()
	}
	return nil
}

func removeRemoteDesktopToken(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return errInvalidPortalTokPath
	}
	if err := checkRemoteTokenNoSymlink(path); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func defaultRemoteDesktopTokenStore() *remoteDesktopTokenStore {
	path, err := defaultRemoteDesktopTokenPath()
	if err != nil {
		return nil
	}
	return &remoteDesktopTokenStore{
		load:  func() (string, error) { return loadRemoteDesktopToken(path) },
		save:  func(token string) error { return saveRemoteDesktopToken(path, token) },
		clear: func() error { return removeRemoteDesktopToken(path) },
	}
}

type portalRemoteDesktopBackend struct {
	mu          sync.Mutex
	conn        *dbus.Conn
	obj         dbus.BusObject
	busName     string
	portalOwner string
	session     dbus.ObjectPath
	stream      uint32
	streams     []portalRemoteStream
	closed      bool
	tokenStore  *remoteDesktopTokenStore
}

func randomPortalToken(prefix string) string {
	var raw [6]byte
	_, _ = rand.Read(raw[:])
	return prefix + "_" + hex.EncodeToString(raw[:])
}

func dialPortalRemoteDesktopBackend(ctx context.Context) (*portalRemoteDesktopBackend, error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, fmt.Errorf("executor: portal session dbus: %w", err)
	}
	b := &portalRemoteDesktopBackend{
		conn:       conn,
		busName:    portalBusName,
		obj:        conn.Object(portalBusName, portalObjectPath),
		tokenStore: defaultRemoteDesktopTokenStore(),
	}
	if err := b.negotiateSessionLocked(ctx); err != nil {
		_ = b.closeLocked()
		return nil, err
	}
	return b, nil
}

func (b *portalRemoteDesktopBackend) name() string { return "wayland-portal-remotedesktop" }

func (b *portalRemoteDesktopBackend) resolvePortalOwnerLocked(ctx context.Context) (string, error) {
	if b.portalOwner != "" {
		return b.portalOwner, nil
	}
	busName := b.busName
	if busName == "" {
		busName = portalBusName
	}
	var owner string
	if err := b.conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, busName).Store(&owner); err != nil {
		return "", fmt.Errorf("executor: portal resolve bus owner: %w", err)
	}
	owner = strings.TrimSpace(owner)
	if !strings.HasPrefix(owner, ":") {
		return "", fmt.Errorf("executor: portal invalid bus owner %q", owner)
	}
	b.portalOwner = owner
	b.obj = b.conn.Object(owner, portalObjectPath)
	return owner, nil
}

func (b *portalRemoteDesktopBackend) callPortalRequestLocked(ctx context.Context, iface, method string, args ...any) (uint32, map[string]dbus.Variant, error) {
	reqCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		reqCtx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}

	portalOwner, err := b.resolvePortalOwnerLocked(reqCtx)
	if err != nil {
		return 0, nil, err
	}

	sigCh := make(chan *dbus.Signal, 16)
	b.conn.Signal(sigCh)
	defer b.conn.RemoveSignal(sigCh)

	reqMatchOpts := []dbus.MatchOption{
		dbus.WithMatchSender(portalOwner),
		dbus.WithMatchInterface(portalRequestIf),
		dbus.WithMatchMember("Response"),
	}
	if err := b.conn.AddMatchSignalContext(reqCtx, reqMatchOpts...); err != nil {
		return 0, nil, fmt.Errorf("executor: portal %s match signal: %w", method, err)
	}
	defer func() {
		_ = b.conn.RemoveMatchSignal(reqMatchOpts...)
	}()

	var reqPath dbus.ObjectPath
	call := b.obj.CallWithContext(reqCtx, iface+"."+method, 0, args...)
	if err := call.Store(&reqPath); err != nil {
		return 0, nil, fmt.Errorf("executor: portal %s: %w", method, err)
	}
	if reqPath == "" {
		return 0, nil, fmt.Errorf("executor: portal %s returned empty request path", method)
	}

	for {
		select {
		case <-reqCtx.Done():
			return 0, nil, fmt.Errorf("executor: portal %s timed out: %w", method, reqCtx.Err())
		case sig := <-sigCh:
			if sig == nil || sig.Name != portalRequestIf+".Response" {
				continue
			}
			// Authenticate unique portal owner sender AND exact returned request object path.
			if sig.Sender != portalOwner || sig.Path != reqPath {
				continue
			}
			if len(sig.Body) < 1 {
				return 0, nil, fmt.Errorf("executor: portal %s malformed response", method)
			}
			code, ok := sig.Body[0].(uint32)
			if !ok {
				return 0, nil, fmt.Errorf("executor: portal %s invalid response code type", method)
			}
			var res map[string]dbus.Variant
			if len(sig.Body) >= 2 {
				if m, ok := sig.Body[1].(map[string]dbus.Variant); ok {
					res = m
				}
			}
			if res == nil {
				res = map[string]dbus.Variant{}
			}
			return code, res, nil
		}
	}
}

func (b *portalRemoteDesktopBackend) closeSessionLocked() {
	if b.session == "" || b.conn == nil {
		return
	}
	target := b.portalOwner
	if target == "" {
		target = b.busName
		if target == "" {
			target = portalBusName
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_ = b.conn.Object(target, b.session).CallWithContext(ctx, portalSessionIf+".Close", 0).Err
	b.session = ""
}

func (b *portalRemoteDesktopBackend) negotiateSessionLocked(ctx context.Context) error {
	var restoreToken string
	if b.tokenStore != nil && b.tokenStore.load != nil {
		if tok, err := b.tokenStore.load(); err == nil {
			restoreToken = strings.TrimSpace(tok)
		}
	}
	err := b.negotiateSessionAttemptLocked(ctx, restoreToken)
	if errors.Is(err, errPortalStaleToken) && restoreToken != "" {
		if b.tokenStore != nil && b.tokenStore.clear != nil {
			_ = b.tokenStore.clear()
		}
		err = b.negotiateSessionAttemptLocked(ctx, "")
	}
	return err
}

func (b *portalRemoteDesktopBackend) negotiateSessionAttemptLocked(ctx context.Context, restoreToken string) error {
	createTok := randomPortalToken("dive_rd_create")
	sessTok := randomPortalToken("dive_rd_sess")
	code, res, err := b.callPortalRequestLocked(ctx, portalRemoteDesktopIf, "CreateSession", map[string]dbus.Variant{
		"handle_token":         dbus.MakeVariant(createTok),
		"session_handle_token": dbus.MakeVariant(sessTok),
	})
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("executor: portal CreateSession rejected/cancelled (code=%d)", code)
	}
	rawSess, ok := res["session_handle"]
	if !ok {
		return errors.New("executor: portal CreateSession omitted session_handle")
	}
	sessStr, ok := rawSess.Value().(string)
	if !ok || sessStr == "" {
		return errors.New("executor: portal CreateSession invalid session_handle")
	}
	b.session = dbus.ObjectPath(sessStr)

	selTok := randomPortalToken("dive_rd_select")
	selOpts := map[string]dbus.Variant{
		"handle_token": dbus.MakeVariant(selTok),
		"types":        dbus.MakeVariant(portalDeviceKeyboard | portalDevicePointer),
		"persist_mode": dbus.MakeVariant(portalPersistPermanent),
	}
	if restoreToken != "" {
		selOpts["restore_token"] = dbus.MakeVariant(restoreToken)
	}
	code, _, err = b.callPortalRequestLocked(ctx, portalRemoteDesktopIf, "SelectDevices", b.session, selOpts)
	if err != nil {
		b.closeSessionLocked()
		return err
	}
	if code == 2 && restoreToken != "" {
		b.closeSessionLocked()
		return errPortalStaleToken
	}
	if code != 0 {
		b.closeSessionLocked()
		return fmt.Errorf("executor: portal SelectDevices rejected/cancelled (code=%d)", code)
	}

	// Select monitor sources before RemoteDesktop.Start so compositors like KDE Plasma return
	// PipeWire stream node IDs required by NotifyPointerMotionAbsolute.
	scTok := randomPortalToken("dive_rd_sc")
	scCode, _, scErr := b.callPortalRequestLocked(ctx, portalScreenCastIf, "SelectSources", b.session, map[string]dbus.Variant{
		"handle_token": dbus.MakeVariant(scTok),
		"types":        dbus.MakeVariant(portalSourceMonitor),
		"multiple":     dbus.MakeVariant(true),
	})
	if scErr != nil {
		b.closeSessionLocked()
		return scErr
	}
	if scCode != 0 {
		b.closeSessionLocked()
		return fmt.Errorf("executor: portal ScreenCast.SelectSources rejected/cancelled (code=%d)", scCode)
	}

	startTok := randomPortalToken("dive_rd_start")
	code, startRes, err := b.callPortalRequestLocked(ctx, portalRemoteDesktopIf, "Start", b.session, "", map[string]dbus.Variant{
		"handle_token": dbus.MakeVariant(startTok),
	})
	if err != nil {
		b.closeSessionLocked()
		return err
	}
	if code == 2 && restoreToken != "" {
		b.closeSessionLocked()
		return errPortalStaleToken
	}
	if code != 0 {
		b.closeSessionLocked()
		return fmt.Errorf("executor: portal Start rejected/cancelled (code=%d)", code)
	}
	if devVar, ok := startRes["devices"]; ok {
		if mask, ok := devVar.Value().(uint32); ok && (mask&(portalDeviceKeyboard|portalDevicePointer)) == 0 {
			b.closeSessionLocked()
			return errors.New("executor: portal RemoteDesktop granted zero input devices")
		}
	}
	if streamsVar, ok := startRes["streams"]; ok {
		if parsed, pErr := parseRemotePortalStreams(streamsVar); pErr == nil && len(parsed) > 0 {
			b.streams = parsed
			b.stream = parsed[0].nodeID
		}
	}
	// Persist returned restore_token with 0600 permissions (NEVER log token value).
	if tokVar, ok := startRes["restore_token"]; ok {
		if newTok, ok := tokVar.Value().(string); ok && strings.TrimSpace(newTok) != "" {
			if b.tokenStore != nil && b.tokenStore.save != nil {
				_ = b.tokenStore.save(strings.TrimSpace(newTok))
			}
		}
	}
	return nil
}

func parseRemotePortalStreams(v dbus.Variant) ([]portalRemoteStream, error) {
	rawVal := v.Value()
	if rawVal == nil {
		return nil, errors.New("executor: portal streams variant is nil")
	}
	rv := reflect.ValueOf(rawVal)
	if rv.Kind() != reflect.Slice {
		return nil, fmt.Errorf("executor: portal unexpected streams type %T", rawVal)
	}
	out := make([]portalRemoteStream, 0, rv.Len())
	for i := 0; i < rv.Len(); i++ {
		elem := rv.Index(i).Interface()
		var nodeID uint32
		var props map[string]dbus.Variant
		switch t := elem.(type) {
		case []any:
			if len(t) < 2 {
				continue
			}
			n, ok := portalAsUint32(t[0])
			if !ok {
				continue
			}
			p, ok := t[1].(map[string]dbus.Variant)
			if !ok {
				continue
			}
			nodeID, props = n, p
		default:
			er := reflect.ValueOf(elem)
			if er.Kind() == reflect.Struct && er.NumField() >= 2 {
				if n, ok := portalAsUint32(er.Field(0).Interface()); ok {
					if p, ok := er.Field(1).Interface().(map[string]dbus.Variant); ok {
						nodeID, props = n, p
					}
				}
			}
		}
		if nodeID == 0 {
			continue
		}
		st := portalRemoteStream{nodeID: nodeID}
		if x, y, ok := portalVariantInt32Pair(props["position"]); ok {
			st.x, st.y, st.hasPos = x, y, true
		}
		if w, h, ok := portalVariantInt32Pair(props["size"]); ok {
			st.w, st.h, st.hasSz = w, h, true
		}
		out = append(out, st)
	}
	return out, nil
}

func portalAsUint32(val any) (uint32, bool) {
	switch n := val.(type) {
	case uint32:
		return n, true
	case int32:
		if n >= 0 {
			return uint32(n), true
		}
	case uint64:
		if n <= 0xffffffff {
			return uint32(n), true
		}
	}
	return 0, false
}

func portalAsInt32(val any) (int32, bool) {
	switch n := val.(type) {
	case int32:
		return n, true
	case uint32:
		return int32(n), true
	case int:
		return int32(n), true
	}
	return 0, false
}

func portalVariantInt32Pair(v dbus.Variant) (int32, int32, bool) {
	raw := v.Value()
	if raw == nil {
		return 0, 0, false
	}
	if pair, ok := raw.([]any); ok && len(pair) >= 2 {
		a, ok1 := portalAsInt32(pair[0])
		b, ok2 := portalAsInt32(pair[1])
		return a, b, ok1 && ok2
	}
	return 0, 0, false
}

func selectRemoteStreamForPoint(streams []portalRemoteStream, fallbackNode uint32, pt domain.Point) (uint32, domain.Point, error) {
	if len(streams) == 0 {
		if fallbackNode == 0 {
			return 0, domain.Point{}, errors.New("executor: portal RemoteDesktop has no PipeWire stream for absolute pointer motion")
		}
		return fallbackNode, pt, nil
	}
	if len(streams) == 1 {
		st := streams[0]
		outPt := pt
		if st.hasPos {
			outPt.X -= float64(st.x)
			outPt.Y -= float64(st.y)
		}
		if st.hasSz && st.w > 0 && st.h > 0 &&
			(outPt.X < 0 || outPt.Y < 0 || outPt.X >= float64(st.w) || outPt.Y >= float64(st.h)) {
			return 0, domain.Point{}, fmt.Errorf("executor: pointer (%.0f,%.0f) outside portal stream bounds %dx%d", pt.X, pt.Y, st.w, st.h)
		}
		return st.nodeID, outPt, nil
	}
	var matched []portalRemoteStream
	for _, st := range streams {
		if st.hasPos && st.hasSz && st.w > 0 && st.h > 0 {
			if pt.X >= float64(st.x) && pt.X < float64(st.x+st.w) &&
				pt.Y >= float64(st.y) && pt.Y < float64(st.y+st.h) {
				matched = append(matched, st)
			}
		}
	}
	if len(matched) != 1 {
		return 0, domain.Point{}, fmt.Errorf("executor: ambiguous or unmapped multi-monitor Wayland RemoteDesktop stream for (%.0f,%.0f) (matches=%d)", pt.X, pt.Y, len(matched))
	}
	chosen := matched[0]
	return chosen.nodeID, domain.Point{
		X: pt.X - float64(chosen.x),
		Y: pt.Y - float64(chosen.y),
	}, nil
}

func (b *portalRemoteDesktopBackend) moveAbs(ctx context.Context, pt domain.Point) error {
	if !isFinite(pt.X) || !isFinite(pt.Y) {
		return errors.New("executor: non-finite portal coordinates")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.session == "" {
		return errors.New("executor: portal session closed")
	}
	nodeID, localPt, err := selectRemoteStreamForPoint(b.streams, b.stream, pt)
	if err != nil {
		return err
	}
	return b.obj.CallWithContext(
		ctx,
		portalRemoteDesktopIf+".NotifyPointerMotionAbsolute",
		0,
		b.session,
		map[string]dbus.Variant{},
		nodeID,
		localPt.X,
		localPt.Y,
	).Err
}

func (b *portalRemoteDesktopBackend) mouseButton(button string, pressed bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.session == "" {
		return errors.New("executor: portal session closed")
	}
	state := uint32(0)
	if pressed {
		state = 1
	}
	return b.obj.Call(
		portalRemoteDesktopIf+".NotifyPointerButton",
		0,
		b.session,
		map[string]dbus.Variant{},
		int32(linuxButtonCode(button)),
		state,
	).Err
}

func (b *portalRemoteDesktopBackend) scroll(dx, dy float64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.session == "" {
		return errors.New("executor: portal session closed")
	}
	// Match macOS/Windows sign convention: positive DeltaY scrolls UP (Portal negative vertical steps).
	if steps := int32(math.Round(-dy)); steps != 0 {
		if err := b.obj.Call(
			portalRemoteDesktopIf+".NotifyPointerAxisDiscrete",
			0,
			b.session,
			map[string]dbus.Variant{},
			wlAxisVertical,
			steps,
		).Err; err != nil {
			return err
		}
	}
	if steps := int32(math.Round(dx)); steps != 0 {
		if err := b.obj.Call(
			portalRemoteDesktopIf+".NotifyPointerAxisDiscrete",
			0,
			b.session,
			map[string]dbus.Variant{},
			wlAxisHorizontal,
			steps,
		).Err; err != nil {
			return err
		}
	}
	return nil
}

func (b *portalRemoteDesktopBackend) keyPress(ctx context.Context, token string, pressed bool, _ uint32) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.session == "" {
		return errors.New("executor: portal session closed")
	}
	state := uint32(0)
	if pressed {
		state = 1
	}
	if evdev, ok := linuxEvdevCode(token); ok {
		return b.obj.CallWithContext(
			ctx,
			portalRemoteDesktopIf+".NotifyKeyboardKeycode",
			0,
			b.session,
			map[string]dbus.Variant{},
			int32(evdev),
			state,
		).Err
	}
	ks, ok := linuxTokenToKeysym(token)
	if !ok {
		return fmt.Errorf("executor: unknown portal key %q", token)
	}
	return b.obj.CallWithContext(
		ctx,
		portalRemoteDesktopIf+".NotifyKeyboardKeysym",
		0,
		b.session,
		map[string]dbus.Variant{},
		int32(ks),
		state,
	).Err
}

func (b *portalRemoteDesktopBackend) typeText(ctx context.Context, text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.session == "" {
		return errors.New("executor: portal session closed")
	}
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		r := runes[i]
		if r == '\r' && i+1 < len(runes) && runes[i+1] == '\n' {
			continue
		}
		ks, ok := runeToX11Keysym(r)
		if !ok {
			continue
		}
		if err := b.obj.CallWithContext(
			ctx,
			portalRemoteDesktopIf+".NotifyKeyboardKeysym",
			0,
			b.session,
			map[string]dbus.Variant{},
			int32(ks),
			uint32(1),
		).Err; err != nil {
			return err
		}
		if err := b.obj.CallWithContext(
			ctx,
			portalRemoteDesktopIf+".NotifyKeyboardKeysym",
			0,
			b.session,
			map[string]dbus.Variant{},
			int32(ks),
			uint32(0),
		).Err; err != nil {
			return err
		}
	}
	return nil
}

func (b *portalRemoteDesktopBackend) roundtrip(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.session == "" {
		return errors.New("executor: portal session closed")
	}
	// Query Properties.Get as a lightweight ordered D-Bus barrier on the portal connection.
	var v dbus.Variant
	return b.obj.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, portalRemoteDesktopIf, "AvailableDeviceTypes").Store(&v)
}

func (b *portalRemoteDesktopBackend) closeLocked() error {
	if b.closed {
		return nil
	}
	b.closed = true
	b.closeSessionLocked()
	// Note: dbus.SessionBus() returns a shared process-wide bus connection; do not close it directly.
	return nil
}

func (b *portalRemoteDesktopBackend) close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closeLocked()
}
