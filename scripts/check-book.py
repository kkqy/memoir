"""只在本机的临时试访库运行。经管理后台邀请，核对两种出版文件中的中文正文。"""

import io
import json
import os
import re
import subprocess
import urllib.parse
import urllib.request
import zipfile

base = "http://127.0.0.1:8080"
admin = urllib.request.build_opener(urllib.request.HTTPCookieProcessor())


def submit(path, **fields):
    data = urllib.parse.urlencode(fields).encode()
    with admin.open(base + "/admin/" + path, data, timeout=15) as response:
        return response.read().decode()


submit("login", username=os.environ["ADMIN_USERNAME"], password=os.environ["ADMIN_PASSWORD"])
page = submit("narrators", alias="镜像试访")
invite = re.search(r'id="invite" readonly value="([^"]+)"', page)
assert invite, "后台没有返回试访码"


def api(path, data=None, method=None):
    headers = {"Authorization": "Bearer " + invite[1], "Content-Type": "application/json"}
    body = json.dumps(data).encode() if data is not None else None
    request = urllib.request.Request(base + "/api" + path, body, headers, method=method)
    with urllib.request.urlopen(request, timeout=30) as response:
        return response.read()


book = json.loads(api("/books"))["book"]
path = f"/books/{book['id']}"
book["title"] = "我的第一份工作"
api(path, {"title": book["title"]}, method="PATCH")
expected = "我1973年在大连工作。"
api(path + "/entries", {"body": "我1972年在沈阳工作。"})
api(path + "/entries", {"body": "我说错了，" + expected, "voice": True})
api(path + "/entries", {"body": "那年我和哥哥吵了一架。"})
api(path + "/entries", {"body": "别写进书里。"})
draft = json.loads(api(path + "/suggest/memoir", {}))["text"]
assert draft == expected, f"改口、略过后的正文有误，实际为 {draft!r}"
api(path, {"draft": draft}, method="PATCH")

with zipfile.ZipFile(io.BytesIO(api(path + "/export/epub"))) as epub:
    assert f"<p>{expected}</p>" in epub.read("book.xhtml").decode(), "电子书正文有误"
pdf = api(path + "/export/pdf")
result = subprocess.run(["pdftotext", "-f", "3", "-", "-"], input=pdf, stdout=subprocess.PIPE, check=True)
printed = "".join(result.stdout.decode().split())
assert printed == book["title"] + expected + "1", f"内页页眉、正文或起始页码有误，实际为 {printed!r}"
print("管理员邀请、改口、略过、保存书稿和 EPUB、PDF 正文检查通过")
