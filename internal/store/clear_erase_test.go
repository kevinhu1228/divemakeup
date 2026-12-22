package store

import (
	"bytes"
	"context"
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
