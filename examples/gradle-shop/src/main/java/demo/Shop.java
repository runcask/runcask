package demo;

import com.sun.net.httpserver.HttpServer;
import java.net.*;
import java.nio.charset.StandardCharsets;
import java.sql.*;

public final class Shop {
    private static final String PAGE = """
        <!doctype html><html lang="zh-CN"><meta charset="utf-8">
        <meta name="viewport" content="width=device-width,initial-scale=1"><title>本地计数器</title>
        <style>body{background:#edf4f2;color:#153e3a;font:17px/1.7 system-ui;margin:8vh auto;width:min(90%,36em)}
        main{padding:7%;border-radius:24px;background:white}small{letter-spacing:.1em;color:#116554}
        h1{margin:.4em 0}button{font:inherit;color:white;background:#09634f;cursor:pointer;padding:.7em 1.4em;border:0;border-radius:12px}
        button:disabled{opacity:.6}output{display:block;margin:1em 0;font-weight:650}</style>
        <main><small>Project2App · Gradle</small><h1>本地计数器</h1>
        <p>点一下按钮，把新数字写入数据库。停止应用、重新启动后再点一次，看看数字是否接着增长。</p>
        <button id="add">计数加一</button><output id="count" aria-live="polite">等你第一次点击</output></main>
        <script>
        const button=document.getElementById('add'),count=document.getElementById('count')
        button.onclick=async()=>{
          button.disabled=true
          try{
            const r=await fetch('/visit',{method:'POST'}),v=await r.text()
            count.textContent=!r.ok?'写入失败，请检查是否导入了 seeds/visits.sql。':
              v.startsWith('visits=')?'已保存 '+v.slice(7)+' 次':'请在工作台选择 SQLite 或 H2 并导入 seeds/visits.sql。'
          }catch{count.textContent='连接中断，请检查应用是否运行。'}
          finally{button.disabled=false}
        }
        </script></html>
        """;

    static String summary() throws SQLException {
        String url = System.getenv("DB_URL");
        if (url == null) return "shop ready";
        try (Connection c = DriverManager.getConnection(url, System.getenv("DB_USERNAME"), System.getenv("DB_PASSWORD"));
             Statement s = c.createStatement()) {
            s.executeUpdate("UPDATE visits SET total=total+1 WHERE id=1");
            try (ResultSet rs = s.executeQuery("SELECT total FROM visits WHERE id=1")) {
                rs.next();
                return "visits=" + rs.getInt(1);
            }
        }
    }
    public static void main(String[] args) throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", Integer.getInteger("server.port", 8080)), 0);
        server.createContext("/", exchange -> {
            byte[] data;
            int status = 200;
            try {
                boolean home = exchange.getRequestMethod().equals("GET");
                exchange.getResponseHeaders().set("Content-Type", (home ? "text/html" : "text/plain") + "; charset=utf-8");
                String body = home ? PAGE : "shop ready";
                if (exchange.getRequestURI().getPath().equals("/visit") && exchange.getRequestMethod().equals("POST")) body = summary();
                data = body.getBytes(StandardCharsets.UTF_8);
            } catch (SQLException e) {
                status = 500;
                data = "database unavailable".getBytes(StandardCharsets.UTF_8);
            }
            exchange.sendResponseHeaders(status, data.length);
            try (var stream = exchange.getResponseBody()) { stream.write(data); }
        });
        server.start();
    }
}
