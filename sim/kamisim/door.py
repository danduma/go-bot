"""The only way out for a Host that must not see today's internet."""

import select
import socket
import threading
import time


class Door:
    """A proxy on this computer that opens a connection only to the hosts it knows.

    It does not look into the connections, which are encrypted. What the Host wanted to reach
    besides is in `refused`.
    """

    def __init__(self, hosts):
        self.hosts = frozenset(hosts)
        self.refused: list[str] = []
        self._server = socket.create_server(("127.0.0.1", 0))
        self.port = self._server.getsockname()[1]
        threading.Thread(target=self._serve, daemon=True).start()

    def close(self):
        try:
            self._server.shutdown(socket.SHUT_RDWR)  # Wakes the thread that waits in accept.
        except OSError:
            pass  # A Mac says that a listening socket is not connected, and wakes it all the same.
        self._server.close()

    def _serve(self):
        while True:
            try:
                client, _ = self._server.accept()
            except OSError:
                return
            threading.Thread(target=self._pass, args=(client,), daemon=True).start()

    def _pass(self, client):
        with client:
            try:
                client.settimeout(30)
                head = b""
                while b"\r\n\r\n" not in head and len(head) < 65536:
                    part = client.recv(4096)
                    if not part:
                        return
                    head += part
                method, target, *_ = head.split(b"\r\n", 1)[0].decode("latin-1").split(" ")
                if method != "CONNECT" or target not in {f"{host}:443" for host in self.hosts}:
                    self.refused.append(f"{method} {target}")
                    client.sendall(b"HTTP/1.1 403 Not in this simulation\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
                    return
                with self._connect(target.rsplit(":", 1)[0]) as server:
                    client.sendall(b"HTTP/1.1 200 Connected\r\n\r\n")
                    self._join(client, server)
            except (OSError, ValueError):
                pass  # The Host sees a closed connection, as with any network fault.

    @staticmethod
    def _connect(host):
        """Kami gives up after 30 seconds, so an attempt that hangs must not take them all."""
        limit = time.monotonic() + 25
        while True:
            try:
                return socket.create_connection((host, 443), timeout=5)
            except OSError:
                if time.monotonic() > limit - 5:
                    raise
                time.sleep(0.5)

    @staticmethod
    def _join(client, server):
        for each in (client, server):
            each.settimeout(None)
        while True:
            ready, _, _ = select.select([client, server], [], [])
            for source in ready:
                data = source.recv(65536)
                if not data:
                    return
                (server if source is client else client).sendall(data)
