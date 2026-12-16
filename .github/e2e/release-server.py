# A helios-sdk release page on this computer, for the update tests: as on
# GitHub, /latest redirects to the newest tag, and /download/<tag>/<file>
# serves that release's files from <root>/<tag>/.
#
#   python3 -I release-server.py <root> <latest-tag> <port>
import http.server
import sys

root, latest, port = sys.argv[1], sys.argv[2], int(sys.argv[3])


class Release(http.server.SimpleHTTPRequestHandler):
    def __init__(self, *args, **kwargs):
        super().__init__(*args, directory=root, **kwargs)

    def do_GET(self):
        if self.path == "/latest":
            self.send_response(302)
            self.send_header("Location", "/tag/" + latest)
            self.end_headers()
            return
        if not self.path.startswith("/download/"):
            self.send_error(404)
            return
        self.path = self.path[len("/download"):]
        super().do_GET()


http.server.ThreadingHTTPServer(("127.0.0.1", port), Release).serve_forever()
