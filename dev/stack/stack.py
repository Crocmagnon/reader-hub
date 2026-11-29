#!/usr/bin/env python3
"""Helpers for the local stack: Readeck's and Miniflux's APIs, reader-hub's device API, waiting.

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
    stack.py hub count                               number of documents a device sees
    stack.py feed <template> <articles-dir> <articles-url>   print the articles' RSS feed
    stack.py wait-url <url>                          wait until something answers at the URL

Except `readeck token`, `miniflux key` and `feed`, the commands read URLs and tokens from run/env.
Standard library only.
"""

import base64
import glob
import html
import http.cookiejar
import json
import os
import re
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
ENV_FILE = os.path.join(HERE, "run", "env")
DEVICE_GRANT = "urn:ietf:params:oauth:grant-type:device_code"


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


def answers(url):
    """Whether something listens at url; an HTTP error status counts as an answer."""
    try:
        urllib.request.urlopen(url, timeout=5)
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


def hub_sync(env=None):
    """An empty sync as the stack's device: the manifest it gets."""
    env = env or read_env()
    return request("POST", env["READER_HUB_URL"] + "/api/v1/sync", env["READER_HUB_TOKEN"],
                   {"updates": [], "held": {}})[2]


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
        case ["feed", template, articles_dir, articles_url]:
            print(feed(template, articles_dir, articles_url))
        case ["hub", "count"]:
            print(hub_sync()["count"])
        case ["wait-url", url]:
            wait(lambda: answers(url), 30, what=url)
        case _:
            sys.exit(__doc__)


if __name__ == "__main__":
    main(sys.argv[1:])
