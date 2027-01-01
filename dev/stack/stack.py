#!/usr/bin/env python3
"""Helpers for the local stack: the sources' APIs, reader-hub's device API, EPUBs, waiting.

Usable as a library (import stack) or as a CLI:

    stack.py readeck token <url> <user> <password>   print an API token (OAuth device flow)
    stack.py readeck add <article-url>               add a bookmark, wait until loaded, print its ID
    stack.py readeck get <id>                        print the bookmark as JSON
    stack.py readeck archive <id>
    stack.py readeck progress <id> <0-100>
    stack.py miniflux key <url> <user> <password>    print a new API key
    stack.py miniflux entries                        one line per entry: id, status, title
    stack.py miniflux read <id>
    stack.py miniflux unread <id>
    stack.py miniflux flush                          delete the read entries (flush history)
    stack.py miniflux refresh                        refresh every feed
    stack.py bookorbit seed <url> <setup-token> <user> <password>
                                                     create the owner, a library on /books and an
                                                     API key; print the key
    stack.py bookorbit books                         one line per book: id, status, read status,
                                                     progress, title
    stack.py bookorbit status <id> <status>          read, unread, reading…
    stack.py bookorbit progress <id> <0-100>         on the book's primary file
    stack.py bookorbit scan                          rescan every library
    stack.py hub count                               number of documents a device sees
    stack.py hub group <id> <name> <library>…        put the libraries in a plain group (made or
                                                     renamed); the web UI needs OIDC, absent here
    stack.py hub ungroup <id>                        remove the group, its libraries ungrouped
    stack.py github-release <release-dir> <github-url> <out-dir> [kobo]
                                                     a fake GitHub tree in out-dir: the release dir's
                                                     reader-xteink-*.bin (reader-kobo-*.zip with kobo)
                                                     and SHA256SUMS as the fork's latest release
    stack.py feed <template> <articles-dir> <articles-url>   print the articles' RSS feed
    stack.py epub <out> <title> <author> <lang> <chapter.html>…
                                                     an EPUB, one chapter per article's <article>
    stack.py wait-url <url>                          wait until something answers at the URL
    stack.py reserve-port                            print a free port, reserved for this stack
    stack.py release-ports                           give back this stack's ports

Except `readeck token`, `miniflux key`, `bookorbit seed`, `github-release`, `feed`, `epub`,
`reserve-port` and `release-ports`, the commands read URLs and tokens from run/env.
Standard library only.
"""

import base64
import contextlib
import fcntl
import glob
import html
import http.cookiejar
import json
import mimetypes
import os
import random
import re
import shutil
import socket
import sqlite3
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid
import zipfile

HERE = os.path.dirname(os.path.abspath(__file__))
RUN = os.path.realpath(os.environ.get("STACK_RUN") or os.path.join(HERE, "run"))
ENV_FILE = os.path.join(RUN, "env")
DEVICE_GRANT = "urn:ietf:params:oauth:grant-type:device_code"
# Not under HERE: stacks of other clones and worktrees share the machine's ports.
PORTS_DIR = os.path.expanduser("~/.cache/reader-hub-stack-ports")
# Below Linux's ephemeral range (32768-60999), so that no outgoing connection takes one meanwhile.
PORTS = range(20000, 32768)


@contextlib.contextmanager
def _reservations():
    """Holds the lock that every stack of the user takes to read or change the reservations."""
    os.makedirs(PORTS_DIR, exist_ok=True)
    with open(os.path.join(PORTS_DIR, "lock"), "a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        yield


def _owner(path):
    """The run directory named by a reservation, None if there is none."""
    try:
        with open(path) as f:
            return f.read()
    except FileNotFoundError:
        return None


def reserve_port():
    """A port nobody listens on, kept for this stack until release_ports or the removal of RUN."""
    with _reservations():
        for port in random.sample(PORTS, len(PORTS)):
            path = os.path.join(PORTS_DIR, str(port))
            owner = _owner(path)
            if owner and os.path.isdir(owner):
                continue
            with socket.socket() as s:
                try:
                    s.bind(("127.0.0.1", port))
                except OSError:
                    continue
            with open(path, "w") as f:
                f.write(RUN)
            return port
    raise SystemExit("no free port to reserve")


def release_ports():
    with _reservations():
        for path in glob.glob(os.path.join(PORTS_DIR, "[0-9]*")):
            if _owner(path) == RUN:
                os.remove(path)


def read_env(path=ENV_FILE):
    """The KEY=value lines of the env file, as a dict."""
    with open(path) as f:
        return dict(line.rstrip("\n").split("=", 1) for line in f if "=" in line)


def wait(check, timeout=60, step=0.5, what="condition"):
    """Calls check until it returns a truthy value, which is returned."""
    deadline = time.monotonic() + timeout
    while True:
        try:
            result = check()
        except (OSError, urllib.error.URLError):
            result = None
        if result:
            return result
        if time.monotonic() > deadline:
            raise TimeoutError(f"timed out after {timeout}s waiting for {what}")
        time.sleep(step)


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None  # urllib then raises HTTPError on the 3xx


def answers(url):
    """Whether something listens at url; an HTTP error status or a redirect counts as an answer.

    Not following redirects: with the web UI, reader-hub's / leads to devauth's self-signed https.
    """
    try:
        urllib.request.build_opener(_NoRedirect).open(url, timeout=5)
    except urllib.error.HTTPError:
        pass
    return True


def request(method, url, token=None, body=None, form=None, opener=None, headers=None):
    """Sends a request; returns (status, headers, decoded JSON or text). 4xx/5xx raise."""
    headers = {"Accept": "application/json", **(headers or {})}
    data = None
    if token:
        headers["Authorization"] = "Bearer " + token
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    elif form is not None:
        data = urllib.parse.urlencode(form).encode()
        headers["Content-Type"] = "application/x-www-form-urlencoded"
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    with (opener or urllib.request.build_opener()).open(req, timeout=30) as resp:
        raw = resp.read().decode()
        if resp.headers.get_content_type() == "application/json" and raw:
            return resp.status, resp.headers, json.loads(raw)
        return resp.status, resp.headers, raw


def readeck_token(url, user, password):
    """Gets an API token through Readeck's OAuth device flow, granting it as the user."""
    browser = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
    request("POST", url + "/login", form={"username": user, "password": password}, opener=browser)
    _, _, client = request("POST", url + "/api/oauth/client", body={
        "client_name": "reader-hub dev stack",
        "client_uri": "https://github.com/Crocmagnon/reader-hub",
        "software_id": "reader-hub-dev-stack",
        "software_version": "1",
        "grant_types": [DEVICE_GRANT],
    })
    _, _, device = request("POST", url + "/api/oauth/device", body={
        "client_id": client["client_id"],
        "scope": "bookmarks:read bookmarks:write",
    })
    request("POST", url + "/device", form={"user_code": device["user_code"], "granted": "true"}, opener=browser)
    _, _, token = request("POST", url + "/api/oauth/token", body={
        "grant_type": DEVICE_GRANT,
        "client_id": client["client_id"],
        "device_code": device["device_code"],
    })
    return token["access_token"]


class Readeck:
    def __init__(self, url, token):
        self.url, self.token = url, token

    def _call(self, method, path, body=None):
        return request(method, self.url + "/api/bookmarks" + path, self.token, body)

    def add(self, article_url, timeout=60):
        """Adds a bookmark and waits until Readeck has loaded it; returns its ID."""
        _, headers, _ = self._call("POST", "", {"url": article_url})
        bid = headers["Bookmark-Id"]
        wait(lambda: self.get(bid)["loaded"], timeout, what=f"bookmark {bid} to load")
        return bid

    def get(self, bid):
        return self._call("GET", "/" + bid)[2]

    def patch(self, bid, **fields):
        self._call("PATCH", "/" + bid, fields)

    def archive(self, bid):
        self.patch(bid, is_archived=True)

    def set_progress(self, bid, progress):
        self.patch(bid, read_progress=progress)


def readeck_from_env(env=None):
    env = env or read_env()
    return Readeck(env["READECK_URL"], env["READECK_TOKEN"])


class Miniflux:
    def __init__(self, url, token):
        self.url, self.token = url, token

    def _call(self, method, path, body=None):
        return request(method, self.url + "/v1" + path, body=body, headers={"X-Auth-Token": self.token})[2]

    def entries(self):
        return self._call("GET", "/entries?order=id&direction=asc&limit=1000")["entries"]

    def set_status(self, eid, status):
        self._call("PUT", "/entries", {"entry_ids": [int(eid)], "status": status})

    def flush(self):
        self._call("PUT", "/flush-history")

    def refresh(self):
        self._call("PUT", "/feeds/refresh")


def miniflux_key(url, user, password):
    """Creates an API key for the user (Basic auth) and returns its token."""
    basic = base64.b64encode(f"{user}:{password}".encode()).decode()
    _, _, key = request("POST", url + "/v1/api-keys", body={"description": "reader-hub dev stack"},
                        headers={"Authorization": "Basic " + basic})
    return key["token"]


def miniflux_from_env(env=None):
    env = env or read_env()
    return Miniflux(env["MINIFLUX_URL"], env["MINIFLUX_TOKEN"])


class BookOrbit:
    def __init__(self, url, token):
        self.url, self.token = url, token

    def _call(self, method, path, body=None, token=None):
        return request(method, self.url + "/api/v1" + path, token or self.token, body)[2]

    def books(self):
        return self._call("POST", "/books/query", {"sort": [{"field": "addedAt", "dir": "asc"}],
                                                   "pagination": {"page": 0, "size": 200}})["items"]

    def set_status(self, book_id, status):
        self._call("PATCH", f"/books/{int(book_id)}/status", {"status": status})

    def set_progress(self, book_id, percentage):
        book = next(b for b in self.books() if b["id"] == int(book_id))
        file_id = next(f["id"] for f in book["files"] if f["role"] == "primary")
        self._call("PUT", "/reading-progress", {"writes": [{"fileId": file_id, "percentage": percentage}]})

    def scan(self, user, password):
        """Rescans every library; needs a session (manage_libraries), which keys do not get."""
        session = self._call("POST", "/auth/login", {"username": user, "password": password})["accessToken"]
        for library in self._call("GET", "/libraries", token=session):
            self._call("POST", f"/scanner/libraries/{library['id']}/scan", token=session)


def bookorbit_seed(url, setup_token, user, password):
    """Creates the owner, a library on /books (which starts a scan) and an API key; returns its token.

    Keys cannot create keys: the key comes from the setup session.
    """
    bo = BookOrbit(url, None)
    session = request("POST", url + "/api/v1/auth/setup", body={
        "username": user, "name": "Dev", "email": "dev@example.invalid", "password": password,
    }, headers={"X-Setup-Token": setup_token})[2]["accessToken"]
    bo._call("POST", "/libraries", {"name": "Livres", "icon": "book", "folders": ["/books"]}, token=session)
    key = bo._call("POST", "/api-keys", {"name": "reader-hub", "access": "write",
                                         "permissions": ["library_download"], "expiresInDays": None},
                   token=session)
    return key["token"]


def bookorbit_from_env(env=None):
    env = env or read_env()
    return BookOrbit(env["BOOKORBIT_URL"], env["BOOKORBIT_TOKEN"])


def epub(out, title, author, lang, chapters):
    """Writes an EPUB 3: one XHTML chapter per article's <article>, with the images it references."""
    xhtml = []
    images = {}
    for path in chapters:
        with open(path) as f:
            page = f.read()
        body = re.search(r"<article>(.*?)</article>", page, re.S).group(1)
        body = re.sub(r"<(img|br|hr)\b([^>]*?)\s*/?>", r"<\1\2/>", body)  # XHTML void elements
        for src in re.findall(r'src="([^":]+)"', body):
            images[src] = os.path.join(os.path.dirname(path), src)
        name = re.search(r"<title>(.*?)</title>", page, re.S).group(1)
        xhtml.append((name, f'<?xml version="1.0" encoding="utf-8"?>\n<!DOCTYPE html>\n'
                            f'<html xmlns="http://www.w3.org/1999/xhtml" xml:lang="{lang}" lang="{lang}">'
                            f"<head><title>{name}</title></head><body>{body}</body></html>\n"))
    files = [(f"ch{i + 1}.xhtml", "application/xhtml+xml", body) for i, (_, body) in enumerate(xhtml)]
    nav = "".join(f'<li><a href="ch{i + 1}.xhtml">{name}</a></li>' for i, (name, _) in enumerate(xhtml))
    files.append(("nav.xhtml", "application/xhtml+xml",
                  '<?xml version="1.0" encoding="utf-8"?>\n<!DOCTYPE html>\n'
                  '<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops">'
                  f'<head><title>{html.escape(title)}</title></head><body><nav epub:type="toc"><ol>{nav}</ol>'
                  "</nav></body></html>\n"))
    manifest = "".join(f'<item id="ch{i + 1}" href="ch{i + 1}.xhtml" media-type="application/xhtml+xml"/>'
                       for i in range(len(xhtml)))
    manifest += '<item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>'
    manifest += "".join(f'<item id="img{i}" href="{src}" media-type="{mimetypes.guess_type(src)[0]}"/>'
                        for i, src in enumerate(images))
    spine = "".join(f'<itemref idref="ch{i + 1}"/>' for i in range(len(xhtml)))
    opf = ('<?xml version="1.0" encoding="utf-8"?>\n'
           '<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="id">'
           '<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">'
           f'<dc:identifier id="id">urn:uuid:{uuid.uuid5(uuid.NAMESPACE_URL, title)}</dc:identifier>'
           f"<dc:title>{html.escape(title)}</dc:title><dc:creator>{html.escape(author)}</dc:creator>"
           f'<dc:language>{lang}</dc:language><meta property="dcterms:modified">2026-01-01T00:00:00Z</meta>'
           f"</metadata><manifest>{manifest}</manifest><spine>{spine}</spine></package>\n")
    container = ('<?xml version="1.0" encoding="utf-8"?>\n'
                 '<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">'
                 '<rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>'
                 "</rootfiles></container>\n")
    with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
        z.writestr(zipfile.ZipInfo("mimetype"), "application/epub+zip", zipfile.ZIP_STORED)  # first, stored
        z.writestr("META-INF/container.xml", container)
        z.writestr("OEBPS/content.opf", opf)
        for name, _, body in files:
            z.writestr("OEBPS/" + name, body)
        for src, path in images.items():
            z.write(path, "OEBPS/" + src)


def feed(template, articles_dir, articles_url):
    """The RSS feed of the articles: each one's <article> inline, its images by absolute URL."""
    items = []
    for path in sorted(glob.glob(os.path.join(articles_dir, "*.html"))):
        with open(path) as f:
            page = f.read()
        name = os.path.basename(path)
        title = re.search(r"<title>(.*?)</title>", page, re.S).group(1)
        body = re.search(r"<article>(.*?)</article>", page, re.S).group(1)
        body = re.sub(r'src="(?!https?:)', f'src="{articles_url}/', body)
        link = html.escape(f"{articles_url}/{name}")
        items.append(f"<item><title>{title}</title><link>{link}</link><guid>{link}</guid>"
                     f"<description>{html.escape(body)}</description></item>")
    with open(template) as f:
        return f.read().replace("@ARTICLES_URL@", articles_url).replace("@ITEMS@", "\n".join(items))


# The fake releases: project → (tag prefix, asset extension).
FORKS = {"reader-xteink": ("xteink-", "bin"), "reader-kobo": ("kobo-", "zip")}


def github_release(release_dir, github_url, out, project="reader-xteink"):
    """A static tree shaped like GitHub's API: repos/Crocmagnon/<project>/releases/latest (JSON, the
    tag from the asset's name) and the assets under assets/<project>/, which browser_download_url
    point at."""
    prefix, ext = FORKS[project]
    files = sorted(glob.glob(os.path.join(release_dir, f"{project}-*.{ext}")))
    if not files:
        raise SystemExit(f"github-release: no {project}-*.{ext} in {release_dir}")
    m = re.fullmatch(rf"{project}-(.+)-[a-z0-9_]+\.{ext}", os.path.basename(files[0]))
    if not m:
        raise SystemExit(f"github-release: {os.path.basename(files[0])} does not match {project}-<tag>-<device>.{ext}")
    os.makedirs(os.path.join(out, "assets", project), exist_ok=True)
    assets = []
    for path in [*files, os.path.join(release_dir, "SHA256SUMS")]:
        name = os.path.basename(path)
        shutil.copyfile(path, os.path.join(out, "assets", project, name))
        assets.append({"name": name, "size": os.path.getsize(path),
                       "browser_download_url": f"{github_url}/assets/{project}/{name}"})
    latest = os.path.join(out, "repos", "Crocmagnon", project, "releases", "latest")
    os.makedirs(os.path.dirname(latest), exist_ok=True)
    with open(latest, "w") as f:
        json.dump({"tag_name": prefix + m.group(1), "assets": assets}, f)


def hub_sync(env=None):
    """An empty sync as the stack's device: the manifest it gets."""
    env = env or read_env()
    return request("POST", env["READER_HUB_URL"] + "/api/v1/sync", env["READER_HUB_TOKEN"],
                   {"updates": [], "held": {}})[2]


def hub_db():
    """reader-hub's database (the stack has no web UI: it needs an OIDC issuer)."""
    return sqlite3.connect(os.path.join(RUN, "hub-state", "reader-hub.db"), timeout=5)


def hub_group(gid, name, libraries, user="dev"):
    """As the web UI's group form: a plain group (no repeat) holding the libraries, last in order."""
    with contextlib.closing(hub_db()) as db, db:
        db.execute("""INSERT INTO library_groups (user_id, id, position, name, repeat_by, template)
            VALUES (?, ?, (SELECT COALESCE(MAX(position) + 1, 0) FROM library_groups WHERE user_id = ?), ?, '', '{}')
            ON CONFLICT (user_id, id) DO UPDATE SET name = excluded.name""", (user, gid, user, name))
        updated = db.execute(
            f"UPDATE libraries SET group_id = ? WHERE user_id = ? AND id IN ({','.join('?' * len(libraries))})",
            (gid, user, *libraries)).rowcount
        if updated != len(set(libraries)):
            raise SystemExit(f"hub group: {len(set(libraries)) - updated} unknown library id(s) in {libraries}")


def hub_ungroup(gid, user="dev"):
    with contextlib.closing(hub_db()) as db, db:
        db.execute("UPDATE libraries SET group_id = '' WHERE user_id = ? AND group_id = ?", (user, gid))
        db.execute("DELETE FROM library_groups WHERE user_id = ? AND id = ?", (user, gid))


def main(args):
    match args:
        case ["readeck", "token", url, user, password]:
            print(readeck_token(url, user, password))
        case ["readeck", "add", article_url]:
            print(readeck_from_env().add(article_url))
        case ["readeck", "get", bid]:
            print(json.dumps(readeck_from_env().get(bid), indent=2))
        case ["readeck", "archive", bid]:
            readeck_from_env().archive(bid)
        case ["readeck", "progress", bid, progress]:
            readeck_from_env().set_progress(bid, int(progress))
        case ["miniflux", "key", url, user, password]:
            print(miniflux_key(url, user, password))
        case ["miniflux", "entries"]:
            for e in miniflux_from_env().entries():
                print(e["id"], e["status"], e["title"], sep="\t")
        case ["miniflux", ("read" | "unread") as status, eid]:
            miniflux_from_env().set_status(eid, status)
        case ["miniflux", "flush"]:
            miniflux_from_env().flush()
        case ["miniflux", "refresh"]:
            miniflux_from_env().refresh()
        case ["bookorbit", "seed", url, setup_token, user, password]:
            print(bookorbit_seed(url, setup_token, user, password))
        case ["bookorbit", "books"]:
            for b in bookorbit_from_env().books():
                read = (b["readStatus"] or {}).get("status", "-")
                print(b["id"], b["status"], read, b["readingProgress"], b["title"], sep="\t")
        case ["bookorbit", "status", book_id, status]:
            bookorbit_from_env().set_status(book_id, status)
        case ["bookorbit", "progress", book_id, percentage]:
            bookorbit_from_env().set_progress(book_id, float(percentage))
        case ["bookorbit", "scan"]:
            env = read_env()
            bookorbit_from_env(env).scan(env["BOOKORBIT_USER"], env["BOOKORBIT_PASSWORD"])
        case ["epub", out, title, author, lang, *chapters] if chapters:
            epub(out, title, author, lang, chapters)
        case ["github-release", release_dir, github_url, out]:
            github_release(release_dir, github_url, out)
        case ["github-release", release_dir, github_url, out, "kobo"]:
            github_release(release_dir, github_url, out, "reader-kobo")
        case ["feed", template, articles_dir, articles_url]:
            print(feed(template, articles_dir, articles_url))
        case ["hub", "count"]:
            print(hub_sync()["count"])
        case ["hub", "group", gid, name, *libraries] if libraries:
            hub_group(gid, name, libraries)
        case ["hub", "ungroup", gid]:
            hub_ungroup(gid)
        case ["reserve-port"]:
            print(reserve_port())
        case ["release-ports"]:
            release_ports()
        case ["wait-url", url]:
            wait(lambda: answers(url), 30, what=url)
        case _:
            sys.exit(__doc__)


if __name__ == "__main__":
    main(sys.argv[1:])
