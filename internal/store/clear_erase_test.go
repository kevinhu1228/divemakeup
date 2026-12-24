package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
)

const eraseMarker = "ERASE-ME-7f3a"

func countOnDisk(t *testing.T, dbPath, needle string) int {
	t.Helper()
	n := 0
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		raw, err := os.ReadFile(dbPath + suffix)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			t.Fatal(err)
		}
		n += bytes.Count(raw, []byte(needle))
	}
	return n
}

func fillTasks(t *testing.T, s *Store) {
	t.Helper()
	for i := range 20 {
		prompt := fmt.Sprintf("%s-%d %s", eraseMarker, i, bytes.Repeat([]byte("x"), 3000))
		if _, err := s.CreateTask(context.Background(), fmt.Sprintf("t%d", i), "title", prompt, "p"); err != nil {
			t.Fatal(err)
		}
	}
}

// Clearing any scope must erase deleted content from dive.db, -wal, -shm, and -journal
// both while the store is still open and after Close().
func TestClearScopeErasesContentFromDisk(t *testing.T) {
	ctx := context.Background()
	userAccess := VFSAccess{
		PrincipalID:               "ui-erase-test",
		Role:                      domain.RoleUI,
		AllowPermanentMemoryWrite: true,
		Origin:                    OriginUser,
	}
	payload := string(bytes.Repeat([]byte("x"), 3000))

	cases := []struct {
		scope ClearScope
		seed  func(t *testing.T, s *Store) int64
	}{
		{
			scope: ScopeSessionHistory,
			seed: func(t *testing.T, s *Store) int64 {
				fillTasks(t, s)
				// Mark tasks terminal because ScopeSessionHistory preserves active/paused/queued tasks.
				for i := range 20 {
					status := TaskCompleted
					switch i % 3 {
					case 1:
						status = TaskCancelled
					case 2:
						status = TaskFailed
					}
					if err := s.UpdateTaskStatus(ctx, fmt.Sprintf("t%d", i), 0, status, "done", ""); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := s.WriteVFS(ctx, userAccess, "taskt0/notes.md", eraseMarker+"-tasknote "+payload); err != nil {
					t.Fatal(err)
				}
				return 20
			},
		},
		{
			scope: ScopeSharedMemory,
			seed: func(t *testing.T, s *Store) int64 {
				if _, err := s.WriteVFS(ctx, userAccess, "shared/memory.md", eraseMarker+"-shared "+payload); err != nil {
					t.Fatal(err)
				}
				return 1
			},
		},
		{
			scope: ScopePermanentMemory,
			seed: func(t *testing.T, s *Store) int64 {
				if _, err := s.WriteVFS(ctx, userAccess, "memory.md", eraseMarker+"-perm "+payload); err != nil {
					t.Fatal(err)
				}
				if _, err := s.WriteVFS(ctx, userAccess, "preferences.md", eraseMarker+"-prefs "+payload); err != nil {
					t.Fatal(err)
				}
				return 2
			},
		},
		{
			scope: ScopeTaskNotes,
			seed: func(t *testing.T, s *Store) int64 {
				if _, err := s.WriteVFS(ctx, userAccess, "notes.md", eraseMarker+"-notes "+payload); err != nil {
					t.Fatal(err)
				}
				return 1
			},
		},
		{
			scope: ScopeLogs,
			seed: func(t *testing.T, s *Store) int64 {
				now := time.Now().UTC().UnixMilli()
				for i := range 5 {
					if _, err := s.conn.ExecContext(ctx,
						`INSERT INTO audit_logs (session_id, event, created_at_unix_ms) VALUES (?, ?, ?)`,
						fmt.Sprintf("sess-%d", i),
						fmt.Sprintf("%s-log-%d %s", eraseMarker, i, payload),
						now,
					); err != nil {
						t.Fatal(err)
					}
				}
				return 5
			},
		},
	}

	for _, tc := range cases {
		t.Run(string(tc.scope), func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "dive.db")
			s, err := Open(dbPath, "")
			if err != nil {
				t.Fatal(err)
			}
			var secureDelete int
			if err := s.conn.QueryRowContext(ctx, `PRAGMA secure_delete`).Scan(&secureDelete); err != nil || secureDelete != 1 {
				t.Fatalf("expected secure_delete=1, got %d err=%v", secureDelete, err)
			}
			wantCount := tc.seed(t, s)
			if countOnDisk(t, dbPath, eraseMarker) == 0 {
				t.Fatal("setup: marker never reached the disk")
			}
			n, err := s.ClearScope(ctx, tc.scope)
			if err != nil || n != wantCount {
				t.Fatalf("ClearScope(%s) = %d, %v (want %d)", tc.scope, n, err, wantCount)
			}
			// Checked while the database is still open: the user does not have to quit first.
			if got := countOnDisk(t, dbPath, eraseMarker); got != 0 {
				t.Fatalf("%d copies of cleared text still on disk while open", got)
			}
			if _, err := s.CreateTask(ctx, "after", "title", "still works", "p"); err != nil {
				t.Fatalf("store unusable after clear: %v", err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if got := countOnDisk(t, dbPath, eraseMarker); got != 0 {
				t.Fatalf("%d copies of cleared text still on disk after Close", got)
			}
		})
	}
}

// Text freed by an older version, which did not set secure_delete, goes away with the next clear.
func TestClearScopeErasesLeftoversFromOlderVersions(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "dive.db")
	s, err := Open(dbPath, "")
	if err != nil {
		t.Fatal(err)
	}
	fillTasks(t, s)
	for _, stmt := range []string{`PRAGMA secure_delete = OFF`, `DELETE FROM tasks`} {
		if _, err := s.conn.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if countOnDisk(t, dbPath, eraseMarker) == 0 {
		t.Fatal("setup: expected leftovers")
	}
	s, err = Open(dbPath, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClearScope(ctx, ScopeLogs); err != nil {
		t.Fatal(err)
	}
	if got := countOnDisk(t, dbPath, eraseMarker); got != 0 {
		t.Fatalf("%d leftovers still on disk while open", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if got := countOnDisk(t, dbPath, eraseMarker); got != 0 {
		t.Fatalf("%d leftovers still on disk after Close", got)
	}
}

func TestClearScopeSessionHistoryPreservesUnfinishedTasksAndErasesTerminal(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "dive.db")
	s, err := Open(dbPath, "inst-w1")
	if err != nil {
		t.Fatal(err)
	}
	userAccess := VFSAccess{
		PrincipalID:               "ui-user",
		Role:                      domain.RoleUI,
		AllowPermanentMemoryWrite: true,
		Origin:                    OriginUser,
	}
	payload := string(bytes.Repeat([]byte("z"), 3000))

	// Unfinished tasks (active, paused, queued) MUST survive along with their notes.
	// Note: ParseVFSPath maps "task<suffix>/notes.md" to taskID="task<suffix>".
	for _, spec := range []struct {
		id     string
		status TaskStatus
	}{
		{"task_active", TaskActive},
		{"task_paused", TaskPaused},
		{"task_queued", TaskQueued},
	} {
		if _, err := s.CreateTask(ctx, spec.id, spec.id, "KEEP-ME-"+spec.id+" "+payload, "ui-user"); err != nil {
			t.Fatal(err)
		}
		if spec.status != TaskQueued {
			if err := s.UpdateTaskStatus(ctx, spec.id, 0, spec.status, "", ""); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.WriteVFS(ctx, userAccess, spec.id+"/notes.md", "KEEP-NOTE-"+spec.id+" "+payload); err != nil {
			t.Fatal(err)
		}
	}

	// Terminal tasks (completed, cancelled, failed) MUST be deleted and physically erased.
	for _, spec := range []struct {
		id     string
		status TaskStatus
	}{
		{"task_done", TaskCompleted},
		{"task_cancel", TaskCancelled},
		{"task_fail", TaskFailed},
	} {
		if _, err := s.CreateTask(ctx, spec.id, spec.id, eraseMarker+"-"+spec.id+" "+payload, "ui-user"); err != nil {
			t.Fatal(err)
		}
		if err := s.UpdateTaskStatus(ctx, spec.id, 0, spec.status, "finished", ""); err != nil {
			t.Fatal(err)
		}
		if _, err := s.WriteVFS(ctx, userAccess, spec.id+"/notes.md", eraseMarker+"-note-"+spec.id+" "+payload); err != nil {
			t.Fatal(err)
		}
	}
	// Orphaned task notes (no row in tasks) must also be removed.
	if _, err := s.WriteVFS(ctx, userAccess, "task_orphan/notes.md", eraseMarker+"-orphan "+payload); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteVFS(ctx, userAccess, "memory.md", "KEEP-MEM "+payload); err != nil {
		t.Fatal(err)
	}

	if countOnDisk(t, dbPath, eraseMarker) == 0 {
		t.Fatal("setup: terminal marker never reached disk")
	}

	n, err := s.ClearScope(ctx, ScopeSessionHistory)
	if err != nil || n != 3 {
		t.Fatalf("ClearScope(ScopeSessionHistory) = %d, %v (want 3)", n, err)
	}

	// Verify terminal tasks & notes are gone and physically erased while open.
	for _, id := range []string{"task_done", "task_cancel", "task_fail"} {
		if _, err := s.GetTask(ctx, id); !errors.Is(err, ErrTaskNotFound) {
			t.Fatalf("terminal task %s should be deleted, got err=%v", id, err)
		}
		if _, err := s.ReadVFS(ctx, userAccess, id+"/notes.md"); !errors.Is(err, ErrVFSNotFound) {
			t.Fatalf("terminal task note %s should be deleted, got err=%v", id, err)
		}
	}
	if _, err := s.ReadVFS(ctx, userAccess, "task_orphan/notes.md"); !errors.Is(err, ErrVFSNotFound) {
		t.Fatalf("orphaned task note should be deleted, got err=%v", err)
	}
	if got := countOnDisk(t, dbPath, eraseMarker); got != 0 {
		t.Fatalf("%d copies of erased terminal content still on disk while open", got)
	}

	// Verify active, paused, queued tasks & their notes AND permanent memory are intact.
	for _, spec := range []struct {
		id     string
		status TaskStatus
	}{
		{"task_active", TaskActive},
		{"task_paused", TaskPaused},
		{"task_queued", TaskQueued},
	} {
		gotTask, err := s.GetTask(ctx, spec.id)
		if err != nil || gotTask.Status != spec.status {
			t.Fatalf("unfinished task %s lost or corrupted: task=%+v err=%v", spec.id, gotTask, err)
		}
		note, err := s.ReadVFS(ctx, userAccess, spec.id+"/notes.md")
		if err != nil || !bytes.Contains([]byte(note.Content), []byte("KEEP-NOTE-"+spec.id)) {
			t.Fatalf("unfinished task note %s lost or corrupted: err=%v", spec.id, err)
		}
	}
	if mem, err := s.ReadVFS(ctx, userAccess, "memory.md"); err != nil || !bytes.Contains([]byte(mem.Content), []byte("KEEP-MEM")) {
		t.Fatalf("permanent memory lost: err=%v", err)
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if got := countOnDisk(t, dbPath, eraseMarker); got != 0 {
		t.Fatalf("%d copies of erased terminal content still on disk after Close", got)
	}
}
