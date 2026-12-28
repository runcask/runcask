package detect

import "testing"

func TestServiceOrder(t *testing.T) {
	a := Service{Name: "stock", Dir: "stock", Route: "/stock", DependsOn: []string{"prices"}}
	b := Service{Name: "prices", Dir: "prices", Route: "/prices"}
	ordered, e := ResolveServices([]Service{a, b}, "/api")
	if e != nil || ordered[0].Name != "prices" {
		t.Fatal(ordered, e)
	}
	for _, tc := range []Service{{Name: "prices", Dir: "../bad"}, {Name: "prices", Dir: "prices", DependsOn: []string{"stock"}}, {Name: "prices", Dir: "prices", Route: "/stock/sub"}, {Name: "prices", Dir: "prices", Route: "/api"}, {Name: "unknown", Dir: "unknown"}} {
		if _, e = ResolveServices([]Service{a, tc}, "/api"); e == nil {
			t.Fatal("invalid service accepted")
		}
	}
}
func TestDuplicateServiceInputs(t *testing.T) {
	for _, svc := range []Service{
		{Name: "extra", Dir: "Stock"},
		{Name: "extra", Dir: "other", DependsOn: []string{"base", "base"}},
	} {
		if _, err := ResolveServices([]Service{{Name: "base", Dir: "stock"}, svc}, ""); err == nil {
			t.Fatal(svc)
		}
	}
	root := projectFixture(t, map[string]string{"project2app.json": `{"main":"portal","services":[{"name":"same","dir":"portal"}]}`, "portal/build.gradle": "plugins { id 'application' }"})
	if Inspect(root, Choices{}).Ready() {
		t.Fatal("main counted twice")
	}
}
func TestServiceRouteConflictWithExtraRoutes(t *testing.T) {
	svc := Service{Name: "files", Dir: "files", Route: "/files"}
	if _, err := ResolveServices([]Service{svc}, "/api", "/files"); err == nil {
		t.Fatal("service route overlapping extra proxy route accepted")
	}
	if _, err := ResolveServices([]Service{{Name: "files", Dir: "files", Route: "/files/sub"}}, "/api", "/files"); err == nil {
		t.Fatal("service subroute overlapping extra proxy route accepted")
	}
	root := projectFixture(t, map[string]string{
		"runcask.json":        `{"main":"portal","services":[{"name":"files","dir":"files","route":"/files"}]}`,
		"portal/build.gradle": "plugins { id 'application' }",
		"files/build.gradle":  "plugins { id 'application' }",
	})
	if Inspect(root, Choices{Routes: "/files"}).Ready() {
		t.Fatal("Inspect accepted service route overlapping main extra route")
	}
	if !Inspect(root, Choices{Routes: "/ws"}).Ready() {
		t.Fatal("Inspect rejected non-overlapping extra route")
	}
}
