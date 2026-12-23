//go:build linux

package observe

import (
	"context"
	"encoding/binary"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
)

type fakeObserveOutputSpec struct {
	name      string
	pw, ph    int32
	wlX, wlY  int32
	scale     int32
	transform int32
	xdgX      int32
	xdgY      int32
	xdgW      int32
	xdgH      int32
	xdgName   string
}

func startFakeObserveWaylandServer(t *testing.T, advertiseXdg bool, specs []fakeObserveOutputSpec) string {
	t.Helper()
	dir := t.TempDir()
	sock := filepath.Join(dir, "wayland-0")
	addr, err := net.ResolveUnixAddr("unix", sock)
	if err != nil {
		t.Fatalf("resolve unix addr: %v", err)
	}
	ln, err := net.ListenUnix("unix", addr)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		conn, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		defer conn.Close()

		type boundOut struct {
			spec     fakeObserveOutputSpec
			wlOutID  uint32
			xdgOutID uint32
		}
		bound := make([]*boundOut, len(specs))
		for i, sp := range specs {
			bound[i] = &boundOut{spec: sp}
		}

		var regID, xdgMgrID uint32
		outIdx := 0
		for {
			objID, opcode, payload, err := wlRecvMsg(conn)
			if err != nil {
				return
			}
			if objID == wlDisplayID && opcode == wlDisplayGetRegOp && len(payload) >= 4 {
				regID = binary.LittleEndian.Uint32(payload[0:4])
				emitGlobal := func(name uint32, iface string, ver uint32) {
					var p []byte
					p = append(p, wlUint32(name)...)
					p = append(p, wlString(iface)...)
					p = append(p, wlUint32(ver)...)
					_ = wlSendMsg(conn, regID, wlRegistryEvGlobal, p)
				}
				for i := range specs {
					emitGlobal(uint32(i+1), "wl_output", 4)
				}
				if advertiseXdg {
					// Emit after wl_output globals to ensure binding works regardless of registry order.
					emitGlobal(uint32(len(specs)+10), "zxdg_output_manager_v1", 3)
				}
				continue
			}
			if objID == regID && opcode == wlRegistryBindOp && len(payload) >= 12 {
				iface, next, ok := wlReadString(payload, 4)
				if ok && next+8 <= len(payload) {
					newID := binary.LittleEndian.Uint32(payload[next+4 : next+8])
					switch iface {
					case "wl_output":
						if outIdx < len(bound) {
							bound[outIdx].wlOutID = newID
							outIdx++
						}
					case "zxdg_output_manager_v1":
						xdgMgrID = newID
					}
				}
				continue
			}
			if objID == xdgMgrID && xdgMgrID != 0 && opcode == zxdgOutputMgrOpGetXdgOutput && len(payload) >= 8 {
				xdgOutID := binary.LittleEndian.Uint32(payload[0:4])
				wlOutID := binary.LittleEndian.Uint32(payload[4:8])
				for _, b := range bound {
					if b.wlOutID == wlOutID {
						b.xdgOutID = xdgOutID
					}
				}
				continue
			}
			if objID == wlDisplayID && opcode == wlDisplaySyncOp && len(payload) >= 4 {
				cbID := binary.LittleEndian.Uint32(payload[0:4])
				for _, b := range bound {
					if b.wlOutID != 0 {
						var geom []byte
						geom = append(geom, wlUint32(uint32(b.spec.wlX))...)
						geom = append(geom, wlUint32(uint32(b.spec.wlY))...)
						geom = append(geom, wlUint32(344)...)
						geom = append(geom, wlUint32(194)...)
						geom = append(geom, wlUint32(0)...)
						geom = append(geom, wlString("KWin")...)
						geom = append(geom, wlString("Panel")...)
						geom = append(geom, wlUint32(uint32(b.spec.transform))...)
						_ = wlSendMsg(conn, b.wlOutID, wlOutputEvGeometry, geom)

						var mode []byte
						mode = append(mode, wlUint32(wlOutputModeCurr)...)
						mode = append(mode, wlUint32(uint32(b.spec.pw))...)
						mode = append(mode, wlUint32(uint32(b.spec.ph))...)
						mode = append(mode, wlUint32(60000)...)
						_ = wlSendMsg(conn, b.wlOutID, wlOutputEvMode, mode)

						_ = wlSendMsg(conn, b.wlOutID, wlOutputEvScale, wlUint32(uint32(b.spec.scale)))
						if b.spec.name != "" {
							_ = wlSendMsg(conn, b.wlOutID, wlOutputEvName, wlString(b.spec.name))
						}
						_ = wlSendMsg(conn, b.wlOutID, wlOutputEvDone, nil)
					}
					if b.xdgOutID != 0 {
						var pos []byte
						pos = append(pos, wlUint32(uint32(b.spec.xdgX))...)
						pos = append(pos, wlUint32(uint32(b.spec.xdgY))...)
						_ = wlSendMsg(conn, b.xdgOutID, zxdgOutputEvLogicalPos, pos)

						var sz []byte
						sz = append(sz, wlUint32(uint32(b.spec.xdgW))...)
						sz = append(sz, wlUint32(uint32(b.spec.xdgH))...)
						_ = wlSendMsg(conn, b.xdgOutID, zxdgOutputEvLogicalSize, sz)
						if b.spec.xdgName != "" {
							_ = wlSendMsg(conn, b.xdgOutID, zxdgOutputEvName, wlString(b.spec.xdgName))
						}
						_ = wlSendMsg(conn, b.xdgOutID, zxdgOutputEvDone, nil)
					}
				}
				_ = wlSendMsg(conn, cbID, wlCallbackEvDone, wlUint32(0))
			}
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	return sock
}

func TestEnumerateWaylandOutputs_XdgOutputFractionalScale125(t *testing.T) {
	specs := []fakeObserveOutputSpec{
		{
			name: "eDP-1", pw: 1920, ph: 1080, wlX: 0, wlY: 0, scale: 2,
			xdgX: 0, xdgY: 0, xdgW: 1536, xdgH: 864,
		},
		{
			name: "HDMI-A-1", pw: 2560, ph: 1440, wlX: 0, wlY: 0, scale: 2,
			xdgX: 1536, xdgY: 0, xdgW: 2048, xdgH: 1152,
		},
	}

	t.Run("kwin_125_with_xdg_output", func(t *testing.T) {
		sock := startFakeObserveWaylandServer(t, true, specs)
		t.Setenv("WAYLAND_DISPLAY", filepath.Base(sock))
		t.Setenv("XDG_RUNTIME_DIR", filepath.Dir(sock))

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		outs, err := enumerateWaylandOutputs(ctx)
		if err != nil {
			t.Fatalf("enumerateWaylandOutputs failed: %v", err)
		}
		if len(outs) != 2 {
			t.Fatalf("expected 2 outputs, got %d: %+v", len(outs), outs)
		}
		want0 := domain.Rect{X: 0, Y: 0, Width: 1536, Height: 864}
		want1 := domain.Rect{X: 1536, Y: 0, Width: 2048, Height: 1152}
		if outs[0].LogicalBounds != want0 || outs[0].ScaleFactor != 1.25 {
			t.Fatalf("eDP-1 mismatch: got bounds=%+v scale=%v, want %+v scale=1.25", outs[0].LogicalBounds, outs[0].ScaleFactor, want0)
		}
		if outs[1].LogicalBounds != want1 || outs[1].ScaleFactor != 1.25 {
			t.Fatalf("HDMI-A-1 mismatch: got bounds=%+v scale=%v, want %+v scale=1.25", outs[1].LogicalBounds, outs[1].ScaleFactor, want1)
		}
		if outs[0].PhysicalBounds != (domain.Rect{X: 0, Y: 0, Width: 1920, Height: 1080}) {
			t.Fatalf("eDP-1 physical mismatch: %+v", outs[0].PhysicalBounds)
		}
	})

	t.Run("rotated_90_xdg_output_no_double_swap", func(t *testing.T) {
		rotSpecs := []fakeObserveOutputSpec{
			{
				pw: 1920, ph: 1080, wlX: 0, wlY: 0, scale: 2, transform: 1,
				xdgX: 0, xdgY: 0, xdgW: 864, xdgH: 1536, xdgName: "DP-ROT",
			},
		}
		sock := startFakeObserveWaylandServer(t, true, rotSpecs)
		t.Setenv("WAYLAND_DISPLAY", filepath.Base(sock))
		t.Setenv("XDG_RUNTIME_DIR", filepath.Dir(sock))

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		outs, err := enumerateWaylandOutputs(ctx)
		if err != nil || len(outs) != 1 {
			t.Fatalf("enumerateWaylandOutputs(rot) failed: outs=%+v err=%v", outs, err)
		}
		if outs[0].RotationDegrees != 90 || outs[0].Name != "DP-ROT" {
			t.Fatalf("unexpected rot/name: %+v", outs[0])
		}
		if outs[0].PhysicalBounds != (domain.Rect{X: 0, Y: 0, Width: 1080, Height: 1920}) {
			t.Fatalf("expected rotated PhysicalBounds 1080x1920, got %+v", outs[0].PhysicalBounds)
		}
		if outs[0].LogicalBounds != (domain.Rect{X: 0, Y: 0, Width: 864, Height: 1536}) || outs[0].ScaleFactor != 1.25 {
			t.Fatalf("expected xdg LogicalBounds 864x1536 scale=1.25, got %+v scale=%v", outs[0].LogicalBounds, outs[0].ScaleFactor)
		}
	})

	t.Run("without_xdg_output_falls_back_to_integer_scale", func(t *testing.T) {
		sock := startFakeObserveWaylandServer(t, false, specs)
		t.Setenv("WAYLAND_DISPLAY", filepath.Base(sock))
		t.Setenv("XDG_RUNTIME_DIR", filepath.Dir(sock))

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		outs, err := enumerateWaylandOutputs(ctx)
		if err != nil || len(outs) != 2 {
			t.Fatalf("enumerateWaylandOutputs(no xdg) failed: outs=%+v err=%v", outs, err)
		}
		if outs[0].LogicalBounds.Width != 960 || outs[0].LogicalBounds.Height != 540 || outs[0].ScaleFactor != 2 {
			t.Fatalf("expected fallback 960x540 scale=2, got %+v", outs[0])
		}
	})
}

func TestAlignPortalStreams_KDEFractional125AndWorkspace(t *testing.T) {
	edpXdg := domain.DisplayInfo{
		ID:             "0",
		Name:           "eDP-1",
		PhysicalBounds: domain.Rect{X: 0, Y: 0, Width: 1920, Height: 1080},
		LogicalBounds:  domain.Rect{X: 0, Y: 0, Width: 1536, Height: 864},
		ScaleFactor:    1.25,
		IsPrimary:      true,
	}
	hdmiXdg := domain.DisplayInfo{
		ID:             "1",
		Name:           "HDMI-A-1",
		PhysicalBounds: domain.Rect{X: 0, Y: 0, Width: 2560, Height: 1440},
		LogicalBounds:  domain.Rect{X: 1536, Y: 0, Width: 2048, Height: 1152},
		ScaleFactor:    1.25,
	}

	// 1. Single monitor eDP-1 stream 1536x864 pos=0,0 WITH xdg_output -> "0" (1.25x).
	metas, err := alignPortalStreamsWithOutputs([]rawPortalStream{
		{nodeID: 72, x: 0, y: 0, w: 1536, h: 864, hasPos: true, hasSz: true},
	}, []domain.DisplayInfo{edpXdg, hdmiXdg})
	if err != nil || len(metas) != 1 || metas[0].displayID != "0" || metas[0].display.ScaleFactor != 1.25 {
		t.Fatalf("with xdg_output eDP-1 failed: metas=%+v err=%v", metas, err)
	}

	// 2. Single monitor eDP-1 stream 1536x864 pos=0,0 WITHOUT xdg_output (integer scale=2: 960x540 & 1280x720).
	edpInt := domain.DisplayInfo{
		ID:             "0",
		Name:           "eDP-1",
		PhysicalBounds: domain.Rect{X: 0, Y: 0, Width: 1920, Height: 1080},
		LogicalBounds:  domain.Rect{X: 0, Y: 0, Width: 960, Height: 540},
		ScaleFactor:    2.0,
		IsPrimary:      true,
	}
	hdmiInt := domain.DisplayInfo{
		ID:             "1",
		Name:           "HDMI-A-1",
		PhysicalBounds: domain.Rect{X: 0, Y: 0, Width: 2560, Height: 1440},
		LogicalBounds:  domain.Rect{X: 0, Y: 0, Width: 1280, Height: 720},
		ScaleFactor:    2.0,
	}
	metas, err = alignPortalStreamsWithOutputs([]rawPortalStream{
		{nodeID: 72, x: 0, y: 0, w: 1536, h: 864, hasPos: true, hasSz: true},
	}, []domain.DisplayInfo{edpInt, hdmiInt})
	if err != nil || len(metas) != 1 || metas[0].displayID != "0" {
		t.Fatalf("proportional fallback eDP-1 failed: metas=%+v err=%v", metas, err)
	}
	if metas[0].display.LogicalBounds != (domain.Rect{X: 0, Y: 0, Width: 1536, Height: 864}) || metas[0].display.ScaleFactor != 1.25 {
		t.Fatalf("unexpected fallback display geometry: %+v", metas[0].display)
	}
	// 2b. Single monitor HDMI-A-1 stream 2048x1152 pos=1536,0 WITHOUT xdg_output -> "1" (1.25x).
	metas, err = alignPortalStreamsWithOutputs([]rawPortalStream{
		{nodeID: 74, x: 1536, y: 0, w: 2048, h: 1152, hasPos: true, hasSz: true},
	}, []domain.DisplayInfo{edpInt, hdmiInt})
	if err != nil || len(metas) != 1 || metas[0].displayID != "1" || metas[0].display.ScaleFactor != 1.25 {
		t.Fatalf("proportional fallback HDMI-A-1 failed: metas=%+v err=%v", metas, err)
	}

	// 3. Two identical 1920x1080 monitors at 1.25x (1536x864) WITHOUT position MUST still fail closed as ambiguous.
	dup1 := edpInt
	dup2 := edpInt
	dup2.ID = "1"
	dup2.IsPrimary = false
	if _, err := alignPortalStreamsWithOutputs([]rawPortalStream{
		{nodeID: 73, w: 1536, h: 864, hasSz: true},
	}, []domain.DisplayInfo{dup1, dup2}); err == nil || !strings.Contains(err.Error(), "ambiguous multi-monitor stream mapping") {
		t.Fatalf("expected ambiguous rejection for duplicate identical monitors, got %v", err)
	}

	// 4. "Entire Workspace" stream 3584x1152 pos=0,0 across eDP-1 + HDMI-A-1 maps to "workspace".
	metas, err = alignPortalStreamsWithOutputs([]rawPortalStream{
		{nodeID: 80, x: 0, y: 0, w: 3584, h: 1152, hasPos: true, hasSz: true},
	}, []domain.DisplayInfo{edpXdg, hdmiXdg})
	if err != nil || len(metas) != 1 {
		t.Fatalf("workspace union match failed: metas=%+v err=%v", metas, err)
	}
	gotWS := metas[0].display
	if gotWS.ID != "workspace" || gotWS.CompositeMemberCSV != "0,1" {
		t.Fatalf("unexpected workspace ID/members: %+v", gotWS)
	}
	if gotWS.LogicalBounds != (domain.Rect{X: 0, Y: 0, Width: 3584, Height: 1152}) {
		t.Fatalf("unexpected workspace LogicalBounds: %+v", gotWS.LogicalBounds)
	}
	// Uniform 1.25x across all workspace members derives clean ScaleFactor=1.25 (4480x1440) without mixing logical X + physical Width (Pi P2-7).
	if gotWS.ScaleFactor != 1.25 || gotWS.PhysicalBounds != (domain.Rect{X: 0, Y: 0, Width: 4480, Height: 1440}) {
		t.Fatalf("expected uniform 1.25x workspace physical=4480x1440, got phys=%+v scale=%v", gotWS.PhysicalBounds, gotWS.ScaleFactor)
	}
	// Mixed scales (e.g. 1.25x + 2.0x) fall back cleanly to ScaleFactor=1.0 (logical desktop pixels).
	hdmiMixed := hdmiXdg
	hdmiMixed.ScaleFactor = 2.0
	metas, err = alignPortalStreamsWithOutputs([]rawPortalStream{
		{nodeID: 81, x: 0, y: 0, w: 3584, h: 1152, hasPos: true, hasSz: true},
	}, []domain.DisplayInfo{edpXdg, hdmiMixed})
	if err != nil || len(metas) != 1 || metas[0].display.ID != "workspace" || metas[0].display.ScaleFactor != 1.0 {
		t.Fatalf("workspace union with mixed scales failed: metas=%+v err=%v", metas, err)
	}

	// 5. 2x2 grid of identical 1920x1080 @ 1.25x monitors maps cleanly to "workspace" instead of failing ambiguous.
	grid := []domain.DisplayInfo{
		{ID: "0", PhysicalBounds: domain.Rect{X: 0, Y: 0, Width: 1920, Height: 1080}, LogicalBounds: domain.Rect{X: 0, Y: 0, Width: 1536, Height: 864}, ScaleFactor: 1.25, IsPrimary: true},
		{ID: "1", PhysicalBounds: domain.Rect{X: 1920, Y: 0, Width: 1920, Height: 1080}, LogicalBounds: domain.Rect{X: 1536, Y: 0, Width: 1536, Height: 864}, ScaleFactor: 1.25},
		{ID: "2", PhysicalBounds: domain.Rect{X: 0, Y: 1080, Width: 1920, Height: 1080}, LogicalBounds: domain.Rect{X: 0, Y: 864, Width: 1536, Height: 864}, ScaleFactor: 1.25},
		{ID: "3", PhysicalBounds: domain.Rect{X: 1920, Y: 1080, Width: 1920, Height: 1080}, LogicalBounds: domain.Rect{X: 1536, Y: 864, Width: 1536, Height: 864}, ScaleFactor: 1.25},
	}
	metas, err = alignPortalStreamsWithOutputs([]rawPortalStream{
		{nodeID: 90, x: 0, y: 0, w: 3072, h: 1728, hasPos: true, hasSz: true},
	}, grid)
	if err != nil || len(metas) != 1 || metas[0].displayID != "workspace" || metas[0].display.CompositeMemberCSV != "0,1,2,3" {
		t.Fatalf("2x2 workspace match failed: metas=%+v err=%v", metas, err)
	}

	// 6. Pi P0-1 regression: a stream LARGER than a single monitor (sx < 1.0, e.g. 3840x2160 against
	// 1920x1080 + 16:10 1920x1200) MUST NEVER bind to single monitor "0" and bypass workspace authorization.
	disp16x10 := domain.DisplayInfo{
		ID:             "1",
		Name:           "DP-2",
		PhysicalBounds: domain.Rect{X: 1920, Y: 0, Width: 1920, Height: 1200},
		LogicalBounds:  domain.Rect{X: 1920, Y: 0, Width: 1920, Height: 1200},
		ScaleFactor:    1.0,
	}
	if _, err := alignPortalStreamsWithOutputs([]rawPortalStream{
		{nodeID: 91, x: 0, y: 0, w: 3840, h: 2160, hasPos: true, hasSz: true},
	}, []domain.DisplayInfo{edpInt, disp16x10}); err == nil || !strings.Contains(err.Error(), "ambiguous multi-monitor stream mapping") {
		t.Fatalf("Pi P0-1: larger-than-monitor stream must fail closed instead of binding to single monitor, got err=%v", err)
	}

	// 7. Pi P1-1 regression: an output reporting integer wl_output.scale=1 MUST NOT match a 1.25x fractional stream (1536x864).
	edpScale1 := edpInt
	edpScale1.ScaleFactor = 1.0
	edpScale1.LogicalBounds = domain.Rect{X: 0, Y: 0, Width: 1920, Height: 1080}
	if _, err := alignPortalStreamsWithOutputs([]rawPortalStream{
		{nodeID: 92, x: 0, y: 0, w: 1536, h: 864, hasPos: true, hasSz: true},
	}, []domain.DisplayInfo{edpScale1, disp16x10}); err == nil || !strings.Contains(err.Error(), "ambiguous multi-monitor stream mapping") {
		t.Fatalf("Pi P1-1: scale=1 output must reject 1.25x stream, got err=%v", err)
	}

	// 8. Entire Workspace without xdg_output when wl_output.geometry carries logical offsets (0,0 and 1536,0) and integer scale=2.
	edpNoXdg := edpInt
	hdmiNoXdg := hdmiInt
	hdmiNoXdg.LogicalBounds.X = 1536
	hdmiNoXdg.PhysicalBounds.X = 1536
	metas, err = alignPortalStreamsWithOutputs([]rawPortalStream{
		{nodeID: 93, x: 0, y: 0, w: 3584, h: 1152, hasPos: true, hasSz: true},
	}, []domain.DisplayInfo{edpNoXdg, hdmiNoXdg})
	if err != nil || len(metas) != 1 || metas[0].display.ID != "workspace" || metas[0].display.CompositeMemberCSV != "0,1" || metas[0].display.ScaleFactor != 1.25 {
		t.Fatalf("workspace without xdg_output failed: metas=%+v err=%v", metas, err)
	}

	// 9. Pi P2-2 regression: missing or duplicate output IDs reject workspace synthesis.
	missingID := hdmiXdg
	missingID.ID = ""
	if _, err := alignPortalStreamsWithOutputs([]rawPortalStream{
		{nodeID: 94, x: 0, y: 0, w: 3584, h: 1152, hasPos: true, hasSz: true},
	}, []domain.DisplayInfo{edpXdg, missingID}); err == nil {
		t.Fatal("Pi P2-2: expected workspace synthesis rejection when an output lacks ID")
	}
}
