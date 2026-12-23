//go:build linux

package observe

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
)

const (
	wlDisplayID        uint32 = 1
	wlRegistryID       uint32 = 2
	wlDisplaySyncOp    uint16 = 0
	wlDisplayGetRegOp  uint16 = 1
	wlDisplayEvError   uint16 = 0
	wlRegistryBindOp   uint16 = 0
	wlRegistryEvGlobal uint16 = 0
	wlCallbackEvDone   uint16 = 0
	wlOutputEvGeometry uint16 = 0
	wlOutputEvMode     uint16 = 1
	wlOutputEvDone     uint16 = 2
	wlOutputEvScale    uint16 = 3
	wlOutputEvName     uint16 = 4
	wlOutputModeCurr   uint32 = 1

	// zxdg_output_manager_v1 & zxdg_output_v1 (xdg-output-unstable-v1)
	zxdgOutputMgrOpGetXdgOutput uint16 = 1
	zxdgOutputEvLogicalPos      uint16 = 0
	zxdgOutputEvLogicalSize     uint16 = 1
	zxdgOutputEvDone            uint16 = 2
	zxdgOutputEvName            uint16 = 3
)

type wlOutputState struct {
	name       string
	xdgName    string
	model      string
	x, y       int32
	width      int32
	height     int32
	scale      int32
	transform  int32
	xdgX, xdgY int32
	xdgW, xdgH int32
	hasXdgPos  bool
	hasXdgSize bool
}

// enumerateWaylandOutputs performs a minimal pure-Go Wayland wire handshake on
// $XDG_RUNTIME_DIR/$WAYLAND_DISPLAY to list wl_output geometries before a Portal session starts.
func enumerateWaylandOutputs(ctx context.Context) ([]domain.DisplayInfo, error) {
	wlDisp := strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY"))
	if wlDisp == "" {
		return nil, errors.New("observe: WAYLAND_DISPLAY is unset")
	}
	sockPath := wlDisp
	if !filepath.IsAbs(sockPath) {
		xdgRuntime := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR"))
		if xdgRuntime == "" {
			return nil, errors.New("observe: XDG_RUNTIME_DIR is unset")
		}
		sockPath = filepath.Join(xdgRuntime, wlDisp)
	}

	timeout := 500 * time.Millisecond
	if dl, ok := ctx.Deadline(); ok {
		if rem := time.Until(dl); rem < timeout {
			timeout = rem
		}
	}
	if timeout <= 0 {
		return nil, context.DeadlineExceeded
	}
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "unix", sockPath)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	nextID := uint32(3)
	allocID := func() uint32 {
		id := nextID
		nextID++
		return id
	}

	if err := wlSendMsg(conn, wlDisplayID, wlDisplayGetRegOp, wlUint32(wlRegistryID)); err != nil {
		return nil, err
	}
	sync1 := allocID()
	if err := wlSendMsg(conn, wlDisplayID, wlDisplaySyncOp, wlUint32(sync1)); err != nil {
		return nil, err
	}

	type pendingGlobal struct {
		name    uint32
		version uint32
	}
	var pending []pendingGlobal
	var xdgMgr *pendingGlobal
	outputs := make(map[uint32]*wlOutputState)
	xdgOutputs := make(map[uint32]*wlOutputState)
	var order []uint32
	sync2 := uint32(0)
	maxMsgs := 2048

	for i := 0; i < maxMsgs; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		objID, opcode, payload, err := wlRecvMsg(conn)
		if err != nil {
			return nil, err
		}
		switch objID {
		case wlDisplayID:
			if opcode == wlDisplayEvError {
				msg, _, _ := wlReadString(payload, 8)
				return nil, fmt.Errorf("observe: wayland protocol error: %s", msg)
			}
		case wlRegistryID:
			if opcode == wlRegistryEvGlobal && len(payload) >= 8 {
				name := binary.LittleEndian.Uint32(payload[0:4])
				iface, next, ok := wlReadString(payload, 4)
				if !ok || next+4 > len(payload) {
					continue
				}
				ver := binary.LittleEndian.Uint32(payload[next : next+4])
				switch iface {
				case "wl_output":
					if ver > 4 {
						ver = 4
					}
					pending = append(pending, pendingGlobal{name: name, version: ver})
				case "zxdg_output_manager_v1":
					if xdgMgr == nil && ver > 0 {
						if ver > 3 {
							ver = 3
						}
						g := pendingGlobal{name: name, version: ver}
						xdgMgr = &g
					}
				}
			}
		case sync1:
			if opcode == wlCallbackEvDone {
				if len(pending) == 0 {
					return nil, nil
				}
				for _, g := range pending {
					outID := allocID()
					var args []byte
					args = append(args, wlUint32(g.name)...)
					args = append(args, wlString("wl_output")...)
					args = append(args, wlUint32(g.version)...)
					args = append(args, wlUint32(outID)...)
					if err := wlSendMsg(conn, wlRegistryID, wlRegistryBindOp, args); err != nil {
						return nil, err
					}
					outputs[outID] = &wlOutputState{scale: 1}
					order = append(order, outID)
				}
				if xdgMgr != nil {
					xdgMgrID := allocID()
					var args []byte
					args = append(args, wlUint32(xdgMgr.name)...)
					args = append(args, wlString("zxdg_output_manager_v1")...)
					args = append(args, wlUint32(xdgMgr.version)...)
					args = append(args, wlUint32(xdgMgrID)...)
					if err := wlSendMsg(conn, wlRegistryID, wlRegistryBindOp, args); err != nil {
						return nil, err
					}
					for _, outID := range order {
						xdgOutID := allocID()
						var req []byte
						req = append(req, wlUint32(xdgOutID)...)
						req = append(req, wlUint32(outID)...)
						if err := wlSendMsg(conn, xdgMgrID, zxdgOutputMgrOpGetXdgOutput, req); err != nil {
							return nil, err
						}
						xdgOutputs[xdgOutID] = outputs[outID]
					}
				}
				sync2 = allocID()
				if err := wlSendMsg(conn, wlDisplayID, wlDisplaySyncOp, wlUint32(sync2)); err != nil {
					return nil, err
				}
			}
		case sync2:
			if sync2 != 0 && opcode == wlCallbackEvDone {
				validCount := 0
				xdgComplete := true
				for _, id := range order {
					st := outputs[id]
					if st == nil || st.width <= 0 || st.height <= 0 {
						continue
					}
					validCount++
					if !st.hasXdgSize || st.xdgW <= 0 || st.xdgH <= 0 {
						xdgComplete = false
					}
				}
				if validCount > 1 && xdgComplete {
					for _, id := range order {
						st := outputs[id]
						if st == nil || st.width <= 0 || st.height <= 0 {
							continue
						}
						if !st.hasXdgPos {
							xdgComplete = false
							break
						}
					}
				}
				var out []domain.DisplayInfo
				for _, id := range order {
					st := outputs[id]
					if st == nil || st.width <= 0 || st.height <= 0 {
						continue
					}
					scale := st.scale
					if scale < 1 {
						scale = 1
					}
					pw := float64(st.width)
					ph := float64(st.height)
					rot := 0
					rotPW, rotPH := pw, ph
					switch st.transform {
					case 1, 5:
						rot = 90
						rotPW, rotPH = ph, pw
					case 2, 6:
						rot = 180
					case 3, 7:
						rot = 270
						rotPW, rotPH = ph, pw
					}
					var lw, lh, scaleFactor float64
					lx, ly := float64(st.x), float64(st.y)
					if xdgComplete && st.hasXdgSize && st.xdgW > 0 && st.xdgH > 0 {
						// zxdg_output_v1.logical_size is already in rotated compositor logical coordinates.
						lw = float64(st.xdgW)
						lh = float64(st.xdgH)
						scaleFactor = float64(scale)
						if sf := rotPW / lw; sf > 0 && !math.IsNaN(sf) && !math.IsInf(sf, 0) {
							scaleFactor = math.Round(sf*10000) / 10000
						}
						if st.hasXdgPos {
							lx, ly = float64(st.xdgX), float64(st.xdgY)
						}
					} else {
						lw = rotPW / float64(scale)
						lh = rotPH / float64(scale)
						scaleFactor = float64(scale)
					}
					name := st.name
					if name == "" {
						name = st.xdgName
					}
					if name == "" {
						name = st.model
					}
					out = append(out, domain.DisplayInfo{
						Name:            name,
						PhysicalBounds:  domain.Rect{X: float64(st.x), Y: float64(st.y), Width: rotPW, Height: rotPH},
						LogicalBounds:   domain.Rect{X: lx, Y: ly, Width: lw, Height: lh},
						ScaleFactor:     scaleFactor,
						RotationDegrees: rot,
					})
				}
				return canonicalizePrimaryFirst(out), nil
			}
		default:
			if st, ok := xdgOutputs[objID]; ok {
				switch opcode {
				case zxdgOutputEvLogicalPos:
					if len(payload) >= 8 {
						st.xdgX = int32(binary.LittleEndian.Uint32(payload[0:4]))
						st.xdgY = int32(binary.LittleEndian.Uint32(payload[4:8]))
						st.hasXdgPos = true
					}
				case zxdgOutputEvLogicalSize:
					if len(payload) >= 8 {
						w := int32(binary.LittleEndian.Uint32(payload[0:4]))
						h := int32(binary.LittleEndian.Uint32(payload[4:8]))
						if w > 0 && h > 0 {
							st.xdgW, st.xdgH, st.hasXdgSize = w, h, true
						}
					}
				case zxdgOutputEvName:
					if n, _, ok := wlReadString(payload, 0); ok && st.xdgName == "" {
						st.xdgName = n
					}
				case zxdgOutputEvDone:
				}
				continue
			}
			st, ok := outputs[objID]
			if !ok {
				continue
			}
			switch opcode {
			case wlOutputEvGeometry:
				if len(payload) >= 20 {
					st.x = int32(binary.LittleEndian.Uint32(payload[0:4]))
					st.y = int32(binary.LittleEndian.Uint32(payload[4:8]))
					_, next, ok1 := wlReadString(payload, 20)
					if ok1 {
						model, next2, ok2 := wlReadString(payload, next)
						if ok2 && next2+4 <= len(payload) {
							st.model = model
							st.transform = int32(binary.LittleEndian.Uint32(payload[next2 : next2+4]))
						}
					}
				}
			case wlOutputEvMode:
				if len(payload) >= 12 {
					flags := binary.LittleEndian.Uint32(payload[0:4])
					if flags&wlOutputModeCurr != 0 {
						st.width = int32(binary.LittleEndian.Uint32(payload[4:8]))
						st.height = int32(binary.LittleEndian.Uint32(payload[8:12]))
					}
				}
			case wlOutputEvScale:
				if len(payload) >= 4 {
					if sc := int32(binary.LittleEndian.Uint32(payload[0:4])); sc >= 1 {
						st.scale = sc
					}
				}
			case wlOutputEvName:
				if n, _, ok := wlReadString(payload, 0); ok {
					st.name = n
				}
			case wlOutputEvDone:
			}
		}
	}
	return nil, errors.New("observe: wayland output enumeration exceeded message limit")
}

func wlUint32(v uint32) []byte {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	return b[:]
}

func wlString(s string) []byte {
	n := len(s) + 1 // trailing NUL
	padded := (n + 3) &^ 3
	out := make([]byte, 4+padded)
	binary.LittleEndian.PutUint32(out[0:4], uint32(n))
	copy(out[4:], s)
	return out
}

func wlReadString(buf []byte, off int) (string, int, bool) {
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

func wlSendMsg(w io.Writer, objID uint32, opcode uint16, payload []byte) error {
	size := 8 + len(payload)
	if size > 65535 {
		return errors.New("observe: wayland message too large")
	}
	hdr := make([]byte, size)
	binary.LittleEndian.PutUint32(hdr[0:4], objID)
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(size)<<16|uint32(opcode))
	copy(hdr[8:], payload)
	_, err := w.Write(hdr)
	return err
}

func wlRecvMsg(r io.Reader) (objID uint32, opcode uint16, payload []byte, err error) {
	var hdr [8]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, 0, nil, err
	}
	objID = binary.LittleEndian.Uint32(hdr[0:4])
	sizeOp := binary.LittleEndian.Uint32(hdr[4:8])
	size := int(sizeOp >> 16)
	opcode = uint16(sizeOp & 0xffff)
	if size < 8 || size > 65536 {
		return 0, 0, nil, fmt.Errorf("observe: invalid wayland message size %d", size)
	}
	payload = make([]byte, size-8)
	if len(payload) > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, 0, nil, err
		}
	}
	return objID, opcode, payload, nil
}
