import java.io.*;
import java.nio.charset.StandardCharsets;
import java.sql.*;
import java.util.Base64;

/** Runs in a fresh database directory. Only table names and status numbers leave the process. */
public final class JdbcInit {
    public static void main(String[] args) {
        int step = 0;
        try {
            DataInputStream data = new DataInputStream(new BufferedInputStream(System.in));
            String password = data.readUTF();
            boolean sqlite = args[0].startsWith("jdbc:sqlite:");
            boolean pg = args[0].startsWith("jdbc:postgresql:");
            if (pg) {
                String master = data.readUTF();
                String name = args[0].substring(args[0].lastIndexOf('/') + 1);
                if (!name.matches("[a-zA-Z][a-zA-Z0-9_-]{0,62}") || !password.matches("[0-9a-f]{64}")) throw new SQLException();
                String admin = args[0].substring(0, args[0].lastIndexOf('/') + 1) + "postgres";
                if (!master.isEmpty()) try (Connection owner = DriverManager.getConnection(admin, "postgres", master);
                     Statement setup = owner.createStatement()) {
                    setup.execute("CREATE ROLE p2a LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '" + password + "'");
                    setup.execute("CREATE DATABASE \"" + name + "\" OWNER p2a");
                }
            }
            try (Connection db = DriverManager.getConnection(args[0], "p2a", sqlite ? "" : password);
                 Statement statement = db.createStatement()) {
                int count = data.readInt();
                for (int i = 0; i < count; i++) {
                    step = i+1;
                    byte[] b = new byte[data.readInt()];
                    data.readFully(b);
                    String sql = new String(b, StandardCharsets.UTF_8);
                    // Xerial executes the entire script with executeUpdate. execute alone
                    // would silently drop every statement after the first one.
                    if (sqlite && sql.trim().matches("(?is)^(?:pragma|select)\\b[^;]*;?\\s*$")) statement.execute(sql);
                    else if (sqlite) statement.executeUpdate(sql);
                    else statement.execute(sql);
                }
                String query = sqlite
                    ? "SELECT name FROM sqlite_master WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%' ORDER BY name LIMIT 200"
                    : pg ? "SELECT table_name FROM information_schema.tables WHERE table_schema='public' ORDER BY table_name LIMIT 200"
                    : "SELECT TABLE_NAME FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA='PUBLIC' ORDER BY TABLE_NAME LIMIT 200";
                try (ResultSet rows = statement.executeQuery(query)) {
                    while (rows.next()) {
                        String name = rows.getString(1);
                        if (name.length() <= 256)
                            System.out.println("TABLE " + Base64.getEncoder().encodeToString(name.getBytes(StandardCharsets.UTF_8)));
                    }
                }
            }
        } catch (Exception e) {
            String state = "NONE";
            int code = 0;
            if (e instanceof SQLException) {
                SQLException sql = (SQLException)e;
                code = sql.getErrorCode();
                if (sql.getSQLState() != null && sql.getSQLState().matches("[A-Z0-9]{5}")) state = sql.getSQLState();
            }
            System.out.println("ERROR " + step + " " + state + " " + code);
            System.exit(1);
        }
    }
}
