package envfile

import (
	"strings"
	"testing"
)

func TestUpdateReplacesInPlaceAndAppends(t *testing.T) {
	src := "# app\nAPP_NAME=\"My App\"\nAPP_URL=http://localhost # old\nexport APP_PORT=80\n\nDB_HOST=pgsql\n"
	got := Update(src, map[string]string{
		"APP_URL":   "https://shop.test",
		"APP_PORT":  "8001",
		"VITE_PORT": "5174",
		"APP_NAME":  "Shop App",
	}, nil)
	want := "# app\nAPP_NAME=\"Shop App\"\nAPP_URL=https://shop.test\nexport APP_PORT=8001\n\nDB_HOST=pgsql\n\n# lazysail\nVITE_PORT=5174\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if again := Update(got, map[string]string{"VITE_PORT": "5175"}, nil); again != "# app\nAPP_NAME=\"Shop App\"\nAPP_URL=https://shop.test\nexport APP_PORT=8001\n\nDB_HOST=pgsql\n\n# lazysail\nVITE_PORT=5175\n" {
		t.Errorf("second update:\n%s", again)
	}
}

func TestUpdateCRLFAndUnset(t *testing.T) {
	src := "A=1\r\nB=2\r\n\r\n# lazysail\r\nC=3\r\n"
	got := Update(src, map[string]string{"A": "x y"}, []string{"C"})
	if want := "A=\"x y\"\r\nB=2\r\n"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestUpdateRoundTripParses(t *testing.T) {
	got := Update("", map[string]string{"K": `va"l #x`}, nil)
	env, err := Parse(strings.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	if env["K"] != `va\"l #x` && env["K"] != `va"l #x` {
		t.Errorf("parsed %q from %q", env["K"], got)
	}
}
