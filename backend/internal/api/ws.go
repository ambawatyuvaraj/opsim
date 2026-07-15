package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"opsim.dev/opsim/backend/internal/infra"
	"opsim.dev/opsim/backend/internal/session"
)

// handleStream is the single multiplexed session stream (BACKEND_SPEC §3,
// decision recorded there): typed JSON frames; terminal frames are a raw PTY
// pipe (ADR-006) and have priority over world/eval frames (§3.1 — world/eval
// frames are dropped for slow subscribers by the hub; terminal bytes never
// route through the hub).
func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// Same-origin via the web proxy or direct localhost:8081 during dev
		// (local-only tool — SYSTEM_ARCH §8).
		OriginPatterns: []string{"localhost:*", "127.0.0.1:*"},
	})
	if err != nil {
		return
	}
	s.log.Info("ws stream open", "session", sessionID)
	defer func() { _ = c.Close(websocket.StatusNormalClosure, "bye") }()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Fan hub frames (world.event / eval.update / clock.tick) onto the socket.
	frames, unsub := s.deps.Hub.Subscribe(sessionID)
	defer unsub()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case f := <-frames:
				data, err := json.Marshal(f)
				if err != nil {
					continue
				}
				wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
				err = c.Write(wctx, websocket.MessageText, data)
				wcancel()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	var pty infra.PTY
	var cmdBuf []byte // transcript line buffer (input keystrokes → command lines)
	defer func() {
		if pty != nil {
			_ = pty.Close()
		}
	}()

	type inFrame struct {
		Type string `json:"type"`
		Data string `json:"data,omitempty"`
		Cols uint16 `json:"cols,omitempty"`
		Rows uint16 `json:"rows,omitempty"`
	}

	for {
		_, msg, err := c.Read(ctx)
		if err != nil {
			return
		}
		var f inFrame
		if err := json.Unmarshal(msg, &f); err != nil {
			continue
		}

		switch f.Type {
		case "terminal.attach":
			if pty != nil {
				continue // one PTY per stream connection
			}
			p, err := s.deps.Manager.OpenTerminal(ctx, sessionID)
			if err != nil {
				s.writeFrame(ctx, c, session.NewFrame("terminal.error", map[string]string{"error": err.Error()}))
				continue
			}
			pty = p
			// PTY → socket pump. Terminal bytes are written directly (highest
			// priority), never queued behind hub frames.
			go func() {
				buf := make([]byte, 32*1024)
				for {
					n, err := p.Read(buf)
					if n > 0 {
						frame := session.NewFrame("terminal.data", map[string]string{
							"data": base64.StdEncoding.EncodeToString(buf[:n]),
						})
						data, _ := json.Marshal(frame)
						wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
						werr := c.Write(wctx, websocket.MessageText, data)
						wcancel()
						if werr != nil {
							cancel()
							return
						}
					}
					if err != nil {
						s.writeFrame(ctx, c, session.NewFrame("terminal.exit", map[string]string{}))
						return
					}
				}
			}()

		case "terminal.data":
			if pty == nil {
				continue
			}
			raw, err := base64.StdEncoding.DecodeString(f.Data)
			if err != nil {
				continue
			}
			// Tee input into the transcript for the post-shift review (#8):
			// buffer keystrokes into command lines, captured on Enter.
			cmdBuf = s.captureTranscript(sessionID, cmdBuf, raw)
			if _, err := pty.Write(raw); err != nil {
				s.writeFrame(ctx, c, session.NewFrame("terminal.exit", map[string]string{}))
			}

		case "terminal.resize":
			if pty != nil && f.Cols > 0 && f.Rows > 0 {
				_ = pty.Resize(f.Cols, f.Rows)
			}
		}
	}
}

// captureTranscript buffers terminal input into command lines and persists each
// on Enter (\r or \n), for the post-shift review (#8). Best-effort: a failed
// store never disrupts the terminal. Control-heavy bytes are ignored so the
// stored line is the command the user actually ran, not raw escape sequences.
func (s *Server) captureTranscript(sessionID string, buf, raw []byte) []byte {
	for _, b := range raw {
		switch {
		case b == '\r' || b == '\n':
			line := sanitizeCmd(buf)
			buf = buf[:0]
			if line != "" {
				go func(l string) {
					sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
					defer cancel()
					simTime := int64(0)
					if a, ok := s.deps.Manager.Get(sessionID); ok && a.Clock != nil {
						simTime = int64(a.Clock.Now())
					}
					_ = s.deps.Store.AppendTranscript(sctx, sessionID, simTime, l)
				}(line)
			}
		case b == 0x7f || b == 0x08: // backspace/DEL
			if len(buf) > 0 {
				buf = buf[:len(buf)-1]
			}
		case b == 0x03: // Ctrl-C: drop the pending line
			buf = buf[:0]
		case b >= 0x20 && b < 0x7f: // printable
			buf = append(buf, b)
		}
		if len(buf) > 4096 {
			buf = buf[:0]
		}
	}
	return buf
}

func sanitizeCmd(b []byte) string {
	return strings.TrimSpace(string(b))
}

func (s *Server) writeFrame(ctx context.Context, c *websocket.Conn, f session.Frame) {
	data, err := json.Marshal(f)
	if err != nil {
		return
	}
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = c.Write(wctx, websocket.MessageText, data)
}
