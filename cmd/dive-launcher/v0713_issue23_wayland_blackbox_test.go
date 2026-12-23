//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func bbWLUint32(v uint32) []byte {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	return b[:]
}

func bbWLString(s string) []byte {
	n := len(s) + 1
	padded := (n + 3) &^ 3
	out := make([]byte, 4+padded)
	binary.LittleEndian.PutUint32(out[0:4], uint32(n))
	copy(out[4:], s)
	return out
}

func bbWLReadString(buf []byte, off int) (string, int, bool) {
	if off < 0 || off+4 > len(buf) {
		return "", 0, false
	}
	n := int(binary.LittleEndian.Uint32(buf[off : off+4]))
	if n < 0 {
		return "", 0, false
	}
	padded := (n + 3) &^ 3
	end := off + 4 + padded
	if end > len(buf) {
		return "", 0, false
	}
	if n == 0 {
		return "", end, true
	}
	raw := buf[off+4 : off+4+n]
	if raw[len(raw)-1] == 0 {
		raw = raw[:len(raw)-1]
	}
	return string(raw), end, true
}

func bbWLSendMsg(w io.Writer, objID uint32, opcode uint16, payload []byte) error {
	size := 8 + len(payload)
	hdr := make([]byte, size)
	binary.LittleEndian.PutUint32(hdr[0:4], objID)
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(size)<<16|uint32(opcode))
	copy(hdr[8:], payload)
	_, err := w.Write(hdr)
	return err
}

func bbWLRecvMsg(r io.Reader) (objID uint32, opcode uint16, payload []byte, err error) {
	var hdr [8]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, 0, nil, err
	}
	objID = binary.LittleEndian.Uint32(hdr[0:4])
	sizeOp := binary.LittleEndian.Uint32(hdr[4:8])
	size := int(sizeOp >> 16)
	opcode = uint16(sizeOp & 0xffff)
	if size > 8 {
		payload = make([]byte, size-8)
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, 0, nil, err
		}
	}
	return objID, opcode, payload, nil
}

func startMockKWin125WaylandSocket(t *testing.T) (runtimeDir, displayName string) {
	t.Helper()
	runtimeDir = t.TempDir()
	displayName = "wayland-kwin-test"
	sockPath := filepath.Join(runtimeDir, displayName)
	addr, err := net.ResolveUnixAddr("unix", sockPath)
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
		for {
			conn, err := ln.AcceptUnix()
			if err != nil {
				return
			}
			go func(c *net.UnixConn) {
				defer c.Close()
				type outSpec struct {
					name     string
					pw, ph   int32
					xdgX     int32
					xdgY     int32
					xdgW     int32
					xdgH     int32
					wlOutID  uint32
					xdgOutID uint32
				}
				specs := []*outSpec{
					{name: "eDP-1", pw: 1920, ph: 1080, xdgX: 0, xdgY: 0, xdgW: 1536, xdgH: 864},
					{name: "HDMI-A-1", pw: 2560, ph: 1440, xdgX: 1536, xdgY: 0, xdgW: 2048, xdgH: 1152},
				}
				var regID, xdgMgrID uint32
				outIdx := 0
				for {
					objID, opcode, payload, err := bbWLRecvMsg(c)
					if err != nil {
						return
					}
					if objID == 1 && opcode == 1 && len(payload) >= 4 { // get_registry
						regID = binary.LittleEndian.Uint32(payload[0:4])
						emitGlobal := func(name uint32, iface string, ver uint32) {
							var p []byte
							p = append(p, bbWLUint32(name)...)
							p = append(p, bbWLString(iface)...)
							p = append(p, bbWLUint32(ver)...)
							_ = bbWLSendMsg(c, regID, 0, p)
						}
						emitGlobal(1, "wl_output", 4)
						emitGlobal(2, "wl_output", 4)
						emitGlobal(3, "zxdg_output_manager_v1", 3)
						continue
					}
					if objID == regID && opcode == 0 && len(payload) >= 12 { // bind
						iface, next, ok := bbWLReadString(payload, 4)
						if ok && next+8 <= len(payload) {
							newID := binary.LittleEndian.Uint32(payload[next+4 : next+8])
							switch iface {
							case "wl_output":
								if outIdx < len(specs) {
									specs[outIdx].wlOutID = newID
									outIdx++
								}
							case "zxdg_output_manager_v1":
								xdgMgrID = newID
							}
						}
						continue
					}
					if objID == xdgMgrID && xdgMgrID != 0 && opcode == 1 && len(payload) >= 8 { // get_xdg_output
						xdgOutID := binary.LittleEndian.Uint32(payload[0:4])
						wlOutID := binary.LittleEndian.Uint32(payload[4:8])
						for _, sp := range specs {
							if sp.wlOutID == wlOutID {
								sp.xdgOutID = xdgOutID
							}
						}
						continue
					}
					if objID == 1 && opcode == 0 && len(payload) >= 4 { // sync
						cbID := binary.LittleEndian.Uint32(payload[0:4])
						for _, sp := range specs {
							if sp.wlOutID != 0 {
								var geom []byte
								geom = append(geom, bbWLUint32(0)...)
								geom = append(geom, bbWLUint32(0)...)
								geom = append(geom, bbWLUint32(344)...)
								geom = append(geom, bbWLUint32(194)...)
								geom = append(geom, bbWLUint32(0)...)
								geom = append(geom, bbWLString("KWin")...)
								geom = append(geom, bbWLString("Panel")...)
								geom = append(geom, bbWLUint32(0)...)
								_ = bbWLSendMsg(c, sp.wlOutID, 0, geom)

								var mode []byte
								mode = append(mode, bbWLUint32(1)...)
								mode = append(mode, bbWLUint32(uint32(sp.pw))...)
								mode = append(mode, bbWLUint32(uint32(sp.ph))...)
								mode = append(mode, bbWLUint32(60000)...)
								_ = bbWLSendMsg(c, sp.wlOutID, 1, mode)
								_ = bbWLSendMsg(c, sp.wlOutID, 3, bbWLUint32(2)) // integer wl_output.scale=2
								_ = bbWLSendMsg(c, sp.wlOutID, 4, bbWLString(sp.name))
							}
							if sp.xdgOutID != 0 {
								var pos []byte
								pos = append(pos, bbWLUint32(uint32(sp.xdgX))...)
								pos = append(pos, bbWLUint32(uint32(sp.xdgY))...)
								_ = bbWLSendMsg(c, sp.xdgOutID, 0, pos)

								var sz []byte
								sz = append(sz, bbWLUint32(uint32(sp.xdgW))...)
								sz = append(sz, bbWLUint32(uint32(sp.xdgH))...)
								_ = bbWLSendMsg(c, sp.xdgOutID, 1, sz)
							}
						}
						_ = bbWLSendMsg(c, cbID, 0, bbWLUint32(0))
					}
				}
			}(conn)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	return runtimeDir, displayName
}

func TestV0713Issue23WaylandDoctorFractional125BlackBox(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping Issue #23 Wayland subprocess black-box test in -short mode")
	}

	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	binDir := t.TempDir()
	for _, target := range []struct {
		name string
		pkg  string
	}{
		{name: "dive-launcher", pkg: "./cmd/dive-launcher"},
		{name: "dive", pkg: "./cmd/dive"},
	} {
		outPath := filepath.Join(binDir, target.name)
		buildCtx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		cmd := exec.CommandContext(buildCtx, "go", "build", "-o", outPath, target.pkg)
		cmd.Dir = repoRoot
		cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "CGO_ENABLED=0")
		out, bErr := cmd.CombinedOutput()
		cancel()
		if bErr != nil {
			t.Fatalf("build %s failed: %v\n%s", target.pkg, bErr, string(out))
		}
	}
	// DiscoverSiblingBinaries checks presence of all sibling regular files before delegating --doctor.
	for _, sibling := range []string{"dive-broker", "dive-approval", "dive-supervisor", "dive-runtime", "dive-mcp"} {
		if err := os.WriteFile(filepath.Join(binDir, sibling), []byte{}, 0o755); err != nil {
			t.Fatalf("write stub sibling %s: %v", sibling, err)
		}
	}

	runtimeDir, displayName := startMockKWin125WaylandSocket(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, filepath.Join(binDir, "dive-launcher"), "--doctor")
	cmd.Env = append(os.Environ(),
		"XDG_RUNTIME_DIR="+runtimeDir,
		"WAYLAND_DISPLAY="+displayName,
		"XDG_CURRENT_DESKTOP=KDE",
		"XDG_SESSION_TYPE=wayland",
		"DISPLAY=",
		"DBUS_SESSION_BUS_ADDRESS=",
	)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("dive-launcher --doctor failed: %v (stdout=%s stderr=%s)", err, stdout.String(), stderr.String())
	}

	var rep struct {
		DisplayCount int `json:"display_count"`
		Displays     []struct {
			ID       string  `json:"id"`
			Scale    float64 `json:"scale"`
			WidthPx  float64 `json:"width_px"`
			HeightPx float64 `json:"height_px"`
			LogicalW float64 `json:"logical_w"`
			LogicalH float64 `json:"logical_h"`
		} `json:"displays"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal --doctor JSON failed: %v\nraw=%s", err, stdout.String())
	}
	if rep.DisplayCount != 2 || len(rep.Displays) != 2 {
		t.Fatalf("expected 2 displays in --doctor output, got count=%d displays=%+v", rep.DisplayCount, rep.Displays)
	}
	if rep.Displays[0].LogicalW != 1536 || rep.Displays[0].LogicalH != 864 || rep.Displays[0].Scale != 1.25 {
		t.Fatalf("display 0 want 1536x864 @ 1.25, got %+v", rep.Displays[0])
	}
	if rep.Displays[1].LogicalW != 2048 || rep.Displays[1].LogicalH != 1152 || rep.Displays[1].Scale != 1.25 {
		t.Fatalf("display 1 want 2048x1152 @ 1.25, got %+v", rep.Displays[1])
	}
}
