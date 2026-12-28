package demo;

import com.sun.net.httpserver.HttpServer;
import java.net.*;
import java.nio.charset.StandardCharsets;

public class Server {
    public static void main(String[] args) throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", Integer.getInteger("server.port", 8080)), 0);
        server.createContext("/", exchange -> {
            String reply = "portal";
            if (!exchange.getRequestURI().getPath().equals("/health")) {
                String upstream = System.getenv("P2A_STOCK_URL");
                URLConnection remote = new URL(upstream + "/").openConnection();
                remote.setConnectTimeout(2000);
                remote.setReadTimeout(2000);
                try (var input = remote.getInputStream()) {
                    reply += " -> " + new String(input.readAllBytes(), StandardCharsets.UTF_8);
                }
            }
            byte[] data = reply.getBytes(StandardCharsets.UTF_8);
            exchange.sendResponseHeaders(200, data.length);
            try (var out = exchange.getResponseBody()) { out.write(data); }
        });
        server.start();
    }
}
