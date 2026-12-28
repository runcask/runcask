package demo;
import jakarta.ws.rs.GET;
import jakarta.ws.rs.Path;

@Path("/")
public class Hello {
    @GET
    public String hello() {
        return "Project2App | Quarkus | Java " + Runtime.version().feature();
    }
}
