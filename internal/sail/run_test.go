package sail

import "testing"

func TestParsePSAndStatus(t *testing.T) {
	out := "a1\trunning\tUp 2 hours\t/home/u/Projects/shop\tlaravel.test\t0.0.0.0:8001->80/tcp, [::]:8001->80/tcp, 0.0.0.0:5174->5174/tcp\n" +
		"a2\trunning\tUp 2 hours (healthy)\t/home/u/Projects/shop\tpgsql\t0.0.0.0:5432->5432/tcp\n" +
		"a3\texited\tExited (0) 1 hour ago\t/home/u/Projects/blog\tlaravel.test\t\n" +
		"a4\trunning\tUp\t\tcaddy\t\n"
	runs := ParsePS(out)
	if len(runs) != 2 {
		t.Fatalf("runs = %v", runs)
	}
	shop := runs["/home/u/Projects/shop"]
	if shop.Status() != Running {
		t.Errorf("shop status = %v", shop.Status())
	}
	app, _ := shop.Service("laravel.test")
	if len(app.Ports) != 2 || app.Ports[0] != 5174 || app.Ports[1] != 8001 {
		t.Errorf("app ports = %v", app.Ports)
	}
	if db, _ := shop.Service("pgsql"); db.Health != "healthy" {
		t.Errorf("db = %+v", db)
	}
	if runs["/home/u/Projects/blog"].Status() != Stopped || (*Run)(nil).Status() != Stopped {
		t.Error("blog must be stopped")
	}

	c := Compose{PortVars: []PortVar{{"APP_PORT", 80, "laravel.test"}, {"FORWARD_DB_PORT", 5432, "pgsql"}, {"VITE_PORT", 5173, "laravel.test"}}}
	got := shop.RestartNeeded(c, map[string]int{"APP_PORT": 8001, "VITE_PORT": 5174, "FORWARD_DB_PORT": 5433})
	if len(got) != 1 || got[0] != "FORWARD_DB_PORT" {
		t.Errorf("restart needed = %v", got)
	}
}
