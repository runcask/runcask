package detect

import "testing"

func TestMatrixEntry(t *testing.T) {
	base := "<project><artifactId>spring-boot</artifactId></project>"
	for _, tc := range []struct {
		src   string
		index bool
		want  string
	}{
		{`@RestController class A { @GetMapping("/hello") public String hello(){return "a";} }`, false, "/hello"},
		{`@RestController @RequestMapping("/v1") class A { @GetMapping(value="/hello") public String hello(@RequestParam(defaultValue="world") String name){return name;} }`, false, "/v1/hello"},
		{`@RestController class A { @GetMapping("/hello") public String hello(){} }`, true, "/"},
		{`@RestController class A { @GetMapping("/a") public String a(){} @GetMapping("/b") public String b(){} }`, false, "/"},
		{`@RestController class A { @GetMapping("/a") public String a(@RequestParam String name){} }`, false, "/"},
		{`@RestController class A { @GetMapping("/a/{id}") public String a(@PathVariable long id){} }`, false, "/"},
	} {
		files := map[string]string{"pom.xml": base, "src/main/java/example/A.java": tc.src}
		if tc.index {
			files["src/main/resources/static/index.html"] = "home"
		}
		r := projectFixture(t, files)
		if p := Scan(r); p.Adapt.Entry != tc.want {
			t.Errorf("%s => %s, want %s", tc.src, p.Adapt.Entry, tc.want)
		}
		if p := Inspect(r, Choices{Entry: "/manual"}); p.Adapt.Entry != "/manual" {
			t.Fatal(p)
		}
	}
}
func TestQuarkusChoices(t *testing.T) {
	r := projectFixture(t, map[string]string{"pom.xml": "<project><groupId>io.quarkus</groupId></project>",
		"src/main/java/F.java": `@Path("/fruit") public class F { @GET public Response list(){} }`,
		"src/main/java/V.java": `@Path("veg") public class V { @GET public Set<String> list(){} }`,
		"src/main/java/U.java": `@Path("users") public class U { @GET @Path("/{name}") public User get(String name){} }`})
	p := Scan(r)
	routes := p.Adapt.Candidates["Entry"]
	if len(routes) != 2 || routes[0] != "/fruit" || routes[1] != "/veg" {
		t.Fatal(routes)
	}
	if v := Inspect(r, Choices{Entry: "/veg"}); v.Adapt.Entry != "/veg" || len(v.Adapt.Candidates["Entry"]) > 0 {
		t.Fatal("manual entry changed")
	}
}
func TestMatrixDrivers(t *testing.T) {
	for _, test := range []struct{ dep, kind string }{
		{"<groupId>com.h2database</groupId><artifactId>h2</artifactId><scope>runtime</scope>", "h2"},
		{"<groupId>com.h2database</groupId><artifactId>h2</artifactId><scope>test</scope>", ""},
		{"<groupId>org.xerial</groupId><artifactId>sqlite-jdbc</artifactId>", "sqlite"},
		{"<groupId>org.postgresql</groupId><artifactId>postgresql</artifactId><scope>test</scope>", ""},
	} {
		r := projectFixture(t, map[string]string{"pom.xml": "<project><dependencies><dependency>" + test.dep + "</dependency></dependencies></project>"})
		if p := Scan(r); p.DBKind != test.kind {
			t.Errorf("%s yielded %s", test.dep, p.DBKind)
		}
	}
}
