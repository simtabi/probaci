import java.io.OutputStream;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.util.Base64;

// Relay passes connections on to probaci's proxy and adds the name and password that sbt's
// own downloader leaves out. It listens inside the container only.
class Relay {
    public static void main(String[] a) throws Exception {
        byte[] who = ("Proxy-Authorization: Basic " + Base64.getEncoder().encodeToString((a[2] + ":" + a[3]).getBytes()) + "\r\nProxy-Connection: close\r\n").getBytes();
        ServerSocket at = new ServerSocket(3128, 50, InetAddress.getLoopbackAddress());
        System.out.println("ready");
        while (true) {
            Socket from = at.accept();
            new Thread(() -> {
                try (from; Socket to = new Socket(a[0], Integer.parseInt(a[1]))) {
                    OutputStream out = to.getOutputStream();
                    for (int b = 0; b != '\n'; out.write(b)) {
                        if ((b = from.getInputStream().read()) < 0) return;
                    }
                    out.write(who);
                    new Thread(() -> {
                        try {
                            from.getInputStream().transferTo(out);
                            to.shutdownOutput();
                        } catch (Exception e) {
                            // the other side is gone
                        }
                    }).start();
                    to.getInputStream().transferTo(from.getOutputStream());
                } catch (Exception e) {
                    // sbt sees a closed connection and says so
                }
            }).start();
        }
    }
}
