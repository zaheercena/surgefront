package migrate

import (
	"testing"
	"testing/fstest"
)

func TestPlan(t *testing.T) {
	files := []File{
		{Version: 1, Name: "identity", Checksum: "aaa"},
		{Version: 2, Name: "routes", Checksum: "bbb"},
	}
	pending, err := Plan(files, []Applied{{Version: 1, Name: "identity", Checksum: "aaa"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Version != 2 {
		t.Fatalf("pending = %#v", pending)
	}

	_, err = Plan(files, []Applied{{Version: 1, Name: "identity", Checksum: "nope"}})
	if err == nil {
		t.Fatal("expected checksum mismatch")
	}
	_, err = Plan(files, []Applied{{Version: 2, Name: "routes", Checksum: "bbb"}})
	if err == nil {
		t.Fatal("expected out-of-order version")
	}
	_, err = Plan(files[:1], []Applied{{Version: 2, Name: "routes", Checksum: "bbb"}})
	if err == nil {
		t.Fatal("expected missing file")
	}
	_, err = Plan(files, []Applied{{Version: 1, Name: "other", Checksum: "aaa"}})
	if err == nil {
		t.Fatal("expected name mismatch")
	}
}

func TestLoadRejectsBadNames(t *testing.T) {
	_, err := Load(fstest.MapFS{
		"0001_ok.up.sql":  {Data: []byte("SELECT 1;")},
		"0002_Bad.up.sql": {Data: []byte("SELECT 2;")},
	})
	if err == nil {
		t.Fatal("expected invalid filename")
	}

	files, err := Load(fstest.MapFS{
		"0002_second.up.sql": {Data: []byte("SELECT 2;")},
		"0001_first.up.sql":  {Data: []byte("SELECT 1;")},
		"README.txt":         {Data: []byte("ignore")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].Version != 1 || files[1].Name != "second" {
		t.Fatalf("files = %#v", files)
	}
	if files[0].Checksum == files[1].Checksum {
		t.Fatal("different files produced the same checksum")
	}
}
