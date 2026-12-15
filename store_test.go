package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sreenivas-sadhu-prabhakara/daily-route-job-sequencer/internal/dispatch"
)

func TestStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.json")

	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("opening the store created a file before anything was saved")
	}

	if err := store.Write(func(board *dispatch.Register) error {
		_, err := board.PutZone(dispatch.Zone{Code: "north", Name: "North ward", WithinMinutes: 10})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// The file holds customers' names and telephone numbers.
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("data file permissions are %o, want 600", mode)
	}

	reopened, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	reopened.Read(func(board *dispatch.Register) {
		if zone, found := board.Zone("north"); !found || zone.WithinMinutes != 10 {
			t.Fatalf("zone after reopening: %+v (found %v)", zone, found)
		}
	})
}

// A failed edit must leave both the file and memory as they were.
func TestAFailedWriteChangesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Write(func(board *dispatch.Register) error {
		_, err := board.PutZone(dispatch.Zone{Code: "", WithinMinutes: 10})
		return err
	}); err == nil {
		t.Fatal("an invalid zone was accepted")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("a rejected edit still wrote the file")
	}
	store.Read(func(board *dispatch.Register) {
		if len(board.Zones) != 0 {
			t.Fatalf("memory was changed by a rejected edit: %+v", board.Zones)
		}
	})
}

// A data file this tool cannot read must stop it, not start it with an empty
// board that looks like a day with no work in it.
func TestACorruptDataFileIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(path); err == nil {
		t.Fatal("a corrupt data file opened as an empty board")
	}
}
