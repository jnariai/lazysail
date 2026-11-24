package diff

import "testing"

func TestUnified(t *testing.T) {
	a := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n"
	b := "1\n2\n3\nfour\n5\n6\n7\n8\n9\n10\n11\n12\n13\n"
	want := `--- a/f
+++ b/f
@@ -1,7 +1,7 @@
 1
 2
 3
-4
+four
 5
 6
 7
@@ -10,3 +10,4 @@
 10
 11
 12
+13
`
	if got := Unified("f", a, b); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if Unified("f", a, a) != "" {
		t.Error("equal inputs must give no diff")
	}
}

func TestUnifiedNewFile(t *testing.T) {
	want := "--- a/f\n+++ b/f\n@@ -0,0 +1,2 @@\n+x\n+y\n"
	if got := Unified("f", "", "x\ny\n"); got != want {
		t.Errorf("got %q", got)
	}
}
