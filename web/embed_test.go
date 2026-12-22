package webspa

import (
	"io/fs"
	"testing"
)

func TestEmbeddedSPAIncludesNextExportAssets(t *testing.T) {
	nextStaticInfo, err := fs.Stat(SPA, "out/_next/static")
	if err != nil {
		t.Fatalf("embedded SPA missing Next static assets: %v", err)
	}
	if !nextStaticInfo.IsDir() {
		t.Fatalf("out/_next/static is not a directory")
	}

	if _, err := fs.Stat(SPA, "out/__next._tree.txt"); err != nil {
		t.Fatalf("embedded SPA missing Next RSC export data: %v", err)
	}
}

func TestEmbeddedChatPages(t *testing.T) {
	for _, name := range []string{"out/support/chat.html", "out/support/chat/closed.html", "out/support/demo.html", "out/sdk/agent-desk-sdk.min.js"} {
		info, err := fs.Stat(SPA, name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if info.IsDir() || info.Size() == 0 {
			t.Errorf("expected non-empty embedded file %s", name)
		}
	}
}
