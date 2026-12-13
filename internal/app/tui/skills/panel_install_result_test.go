package skills

import "testing"

// TestInstallResultDoesNotPopUnrelatedFrame: an install runs off the Update
// goroutine, so by the time it reports back the user may have opened another
// page. The completion may only close the frame it was started from.
func TestInstallResultDoesNotPopUnrelatedFrame(t *testing.T) {
	p, _, _ := testPanel(t, t.TempDir(), t.TempDir(), true, nil)

	install := p.installFrame()
	p.installFrameRef = install
	p.stack = append(p.stack, install)

	// The user navigates elsewhere while the install runs.
	other := p.installFrame()
	p.stack = append(p.stack, other)

	p.Update(installResultMsg{Name: "demo", Scope: scopeGlobal})
	if len(p.stack) != 2 {
		t.Fatalf("stack = %d frames, want the page the user opened kept", len(p.stack))
	}
	if p.stack[len(p.stack)-1] != other {
		t.Fatal("the late result popped a frame it did not start from")
	}

	// The ordinary case still closes the install's own page.
	p.stack = p.stack[:1]
	p.installFrameRef = install
	p.Update(installResultMsg{Name: "demo", Scope: scopeGlobal})
	if len(p.stack) != 0 {
		t.Fatalf("stack = %d frames, want the install frame popped", len(p.stack))
	}
}
