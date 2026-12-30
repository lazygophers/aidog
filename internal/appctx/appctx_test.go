package appctx

import "testing"

type fake struct{}

func (fake) Emit(string, any)           {}
func (fake) ShowPopup(_, _ string) bool { return false }

func mustPanic(t *testing.T, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic")
		}
	}()
	f()
}

func TestInstallLifecycle(t *testing.T) {
	cur = nil
	if TryCtx() != nil {
		t.Fatal("TryCtx before Install should be nil")
	}
	mustPanic(t, func() { Ctx() })
	Install(fake{})
	if Ctx() == nil || TryCtx() == nil {
		t.Fatal("ctx not installed")
	}
	mustPanic(t, func() { Install(fake{}) })
}
