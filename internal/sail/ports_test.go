package sail

import "testing"

func testCompose() Compose {
	return Compose{
		Services: []string{"laravel.test", "pgsql", "mailpit"},
		PortVars: []PortVar{
			{"APP_PORT", 80, "laravel.test"},
			{"FORWARD_DB_PORT", 5432, "pgsql"},
			{"FORWARD_MAILPIT_DASHBOARD_PORT", 8025, "mailpit"},
			{"FORWARD_MAILPIT_PORT", 1025, "mailpit"},
			{"VITE_PORT", 5173, "laravel.test"},
		},
	}
}

func TestAllocateKeepsUniqueAndSlotsTheRest(t *testing.T) {
	a, err := Allocate(AllocRequest{
		Compose:    testCompose(),
		Env:        map[string]string{"APP_PORT": "8080", "VITE_PORT": "5173", "FORWARD_DB_PORT": "80"},
		OtherPorts: map[int]string{5173: "other"},
		OtherSlots: map[int]bool{1: true},
		Listening:  func(p int) bool { return p == 5434 },
	})
	if err != nil {
		t.Fatal(err)
	}
	// slot 1 is taken; slot 2 hits 5434 (listening) for the DB; slot 3 is free.
	want := map[string]int{
		"APP_PORT":                       8080, // kept
		"VITE_PORT":                      5176,
		"FORWARD_DB_PORT":                5435, // 80 is reserved
		"FORWARD_MAILPIT_DASHBOARD_PORT": 8028,
		"FORWARD_MAILPIT_PORT":           1028,
	}
	if a.Slot != 3 {
		t.Errorf("slot = %d", a.Slot)
	}
	for k, v := range want {
		if a.Ports[k] != v {
			t.Errorf("%s = %d, want %d", k, a.Ports[k], v)
		}
	}
	if a.Source["APP_PORT"] != Kept || a.Source["VITE_PORT"] != FromSlot {
		t.Errorf("sources = %v", a.Source)
	}
}

func TestAllocatePrefersCurrentSlotAndIgnoresOwnListeners(t *testing.T) {
	a, err := Allocate(AllocRequest{
		Compose:     testCompose(),
		Env:         map[string]string{"VITE_PORT": "5177"},
		CurrentSlot: 4,
		Listening:   func(p int) bool { return p == 5177 || p == 8004 },
	})
	if err != nil {
		t.Fatal(err)
	}
	// Slot 4 fails: APP_PORT 8004 is busy and not ours. VITE_PORT 5177 is ours.
	if a.Slot != 1 || a.Ports["APP_PORT"] != 8001 || a.Ports["VITE_PORT"] != 5177 {
		t.Errorf("got slot %d ports %v", a.Slot, a.Ports)
	}
}

func TestServicePorts(t *testing.T) {
	c := testCompose()
	c.Services = append(c.Services, "minio")
	got, warnings := ServicePorts(c, map[string]int{"FORWARD_MAILPIT_DASHBOARD_PORT": 8026})
	if len(got) != 1 || got["mailpit"] != 8026 {
		t.Errorf("services = %v", got)
	}
	if len(warnings) != 1 {
		t.Errorf("warnings = %v", warnings)
	}
}
