package demo;

import com.sun.net.httpserver.HttpServer;
import java.net.*;
import java.nio.charset.StandardCharsets;

public class Server {
    public static void main(String[] args) throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", Integer.getInteger("server.port", 8080)), 0);
        server.createContext("/", exchange -> {
            String reply = "prices";
            if (!exchange.getRequestURI().getPath().equals("/health")) {
                reply += " 19.00";
            }
            byte[] data = reply.getBytes(StandardCharsets.UTF_8);
            exchange.sendResponseHeaders(200, data.length);
            try (var out = exchange.getResponseBody()) { out.write(data); }
        });
        server.start();
    }
}
