package demo;
import io.micronaut.runtime.Micronaut;
import io.micronaut.http.annotation.Controller;
import io.micronaut.http.annotation.Get;

@Controller("/")
public class Hello {
    public static void main(String[] args) {
        Micronaut.run(Hello.class, args);
    }

    @Get
    public String hello() {
        return "Project2App | Micronaut | Java " + Runtime.version().feature();
    }
}
