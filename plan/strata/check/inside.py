#!/usr/bin/env python3
"""Checks Strata's image without llama-toolchest. Standard library only.

It runs inside a container of the image; run.sh starts it. Without run.sh (a
rented container made from the image), run the steps by hand, see README.md.

  inside.py files  --build B [--have DIR]   download the files and check them
  inside.py strata --build B                scan, prepare, serve, checks, speed
  inside.py nogpu  --build B                what prepare does without a GPU
  inside.py speed  --build B --url U --label L   speed of another server
  inside.py report                          a table of all results

Everything is below --work (default /work). result.json holds the results; no
key and no host name goes into it.
"""
import argparse
import base64
import concurrent.futures as cf
import glob
import hashlib
import json
import os
import random
import re
import secrets
import shutil
import signal
import socket
import statistics
import struct
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request
import zlib

ROOT = "/opt/strata/terminal"
STRATA = ROOT + "/bin/strata"
PYTHON = ROOT + "/python/bin/python3"
PORT = 8080

UNSLOTH = "unsloth/Qwen4-35B-A3B-GGUF/resolve/3260a77d6f04ad2a5b227b1915b6a1d148140fad/"
NATIVE = "strata-engine/Qwen4-35B-A3B-Strata/resolve/7075570aadec5c33168c9295521d032bc2b83c48/"
GLIMMER = "ISTA-DASLab/Muse-Glimmer-1.5-30B-GSQ-RCO-GGUF/resolve/50d3ef7c9a9df569ab7ada95cb9bd816bb9279e1/"

PLE_SHA = "419b93856e79a6f2338160d98d3b6b75042c57786af92c3010405b7b808dc4b4"
MMPROJ = ("mmproj-BF16.gguf", UNSLOTH + "mmproj-BF16.gguf", 902822144,
          "db3ccef727493272bd338ca87a3e186caaf5fe442118de1c561f7e07ac15a70e")


# Strata's own builds have no tokenizer in the model file. "strata scan" does not
# name these files, but prepare ends without them.
TOKENIZER = [("tokenizer/" + name, NATIVE + "tokenizer/" + name, size, sha) for name, size, sha in (
    ("tokenizer.json", 13305274, "acfb8b5f1aefe5b6705cb33f4bd82e0525efcd6c26658f26a15397696983262e"),
    ("tokenizer_config.json", 8645, "316eca8075beddb07a7b31357de252d0a208b9e550d44ec723459e46c8dafda9"),
    ("chat_template.jinja", 11897, "33d8fe1cbc49b3320af4afe54b00b9cb14dbf26745e2284fa601bbf46eb958e0"),
    ("generation_config.json", 201, "fd7aeda4b1c5c23c80381ab32a06bde66a1da9a0266a3ae75eff7395c83a09fc"),
)]


def qwen_gguf(name, size, sha):
    """An Unsloth build. The second shard has the same content in each of them."""
    stem = f"Qwen4-35B-A3B-{name}"
    return dict(family="qwen4-35b-a3b", model=name, gguf=f"{stem}-00001-of-00002.gguf", mmproj=MMPROJ[0], files=[
        (f"{stem}-00001-of-00002.gguf", f"{UNSLOTH}{name}/{stem}-00001-of-00002.gguf", size, sha),
        (f"{stem}-00002-of-00002.gguf", f"{UNSLOTH}{name}/{stem}-00002-of-00002.gguf", 11520258240, PLE_SHA),
        MMPROJ])


def qwen_native(name, remote, size, sha):
    """One of Strata's own builds, with the files that all of them share."""
    return dict(family="qwen4-35b-a3b", model=name, gguf=None, mmproj=None, files=[
        (f"Qwen4-35B-A3B-{name}.strata", NATIVE + remote, size, sha),
        ("Qwen4-35B-A3B-PLE-Q4.gguf", NATIVE + "Qwen4-35B-A3B-PLE-Q4.gguf", 11520226288,
         "2d98fe1c307fa80497dfc5e10ac47afddee0154a210f420431fe51831cda2c60"),
        ("Qwen4-35B-A3B-MTP.strata", NATIVE + "Qwen4-35B-A3B-MTP-ptq-e45bb9529f2e.strata", 375226368,
         "33251c4b0d37c7f1daae070c85d27636310a097a7353f5595f6e9114a4632248"),
        ("Qwen4-35B-A3B-Vision.strata", NATIVE + "Qwen4-35B-A3B-Vision.strata", 893190144,
         "950cf1924f70cc7022d77a8608e2530441c877c4668095571392ded39f2005b0")] + TOKENIZER)


BUILDS = {
    "ud-iq3_xxs": qwen_gguf("UD-IQ3_XXS", 17214963808, "baf836c679dd4613b4a91948a70e9aa7ca7ce4f5195083f9e46b60b6c0cd9f30"),
    "ud-iq4_xs": qwen_gguf("UD-IQ4_XS", 20516282464, "9ac1d6d207656af457571f7acd06896f0af1a71c40cd14ea1c99d2c1d2bd1832"),
    "ud-q4_k_xl": qwen_gguf("UD-Q4_K_XL", 24719106144, "df7f699db92f4950ec820c89925eb40d912ea6a4c3f0388610b37ffe8a9421e6"),
    "compact": qwen_native("Compact", "Qwen4-35B-A3B-Compact-v3.strata", 15262613504,
                           "8719b8a8062958b26345759020c6f72317ef1a1acd83df2387ca032cf226cbf7"),
    "balanced": qwen_native("Balanced", "Qwen4-35B-A3B-Balanced-v3.strata", 24869666816,
                            "ee776ee9d5603d0c61d8242e536235c908ba99a582a9f1a7527a0044216a8044"),
    "ultra": qwen_native("Ultra", "Qwen4-35B-A3B-Ultra.strata", 28078309376,
                         "63c6473c4e561457590e9b209ad6b0366011a60fdec12f6d74781e2bb2205438"),
    "glimmer-iq3_s": dict(family="glimmer", model="GSQ-RCO-IQ3_S", gguf=None, mmproj=None, files=[
        ("Muse-Glimmer-1.5-30B-GSQ-RCO-IQ3_S.gguf", GLIMMER + "Muse-Glimmer-1.5-30B-GSQ-RCO-IQ3_S.gguf", 13442362880,
         "646f88d3fc5837a5d1c2a5e698c26669c800ca3a693ad069301708849ea984a5"),
        ("dflash-Muse-Glimmer-1.5-30B-Q4_K.gguf", GLIMMER + "dflash-Muse-Glimmer-1.5-30B-Q4_K.gguf", 1645665280,
         "c3e5501f312c505bd77debe4094e45a192aa7b06ec0d7e3a7a3ce0492b15d076"),
        ("mmproj-Muse-Glimmer-1.5-30B-Q8_0.gguf", GLIMMER + "mmproj-Muse-Glimmer-1.5-30B-Q8_0.gguf", 2055298080,
         "8934867026bc5c3a34ae42a2fc56b122c30c4e3e8c6724c3ec5ab598371dc107")]),
}


# --- results -----------------------------------------------------------------

class Results:
    """One section of result.json. It is written after each entry, so a stop
    in the middle loses nothing."""

    def __init__(self, work, section):
        self.path, self.section = os.path.join(work, "result.json"), section
        self.data = dict(checks=[], info={}, speed={})
        self.save()

    def save(self):
        everything = load_json(self.path) or {}
        everything[self.section] = self.data
        with open(self.path + ".new", "w") as f:
            json.dump(everything, f, indent=1)
        os.replace(self.path + ".new", self.path)

    def check(self, name, ok, info=""):
        info = " ".join(str(info).split())[:500]
        self.data["checks"].append(dict(name=name, ok=bool(ok), info=info))
        print(f"{'PASS' if ok else 'FAIL'}  {name}" + (f"  [{info}]" if info else ""), flush=True)
        self.save()
        return bool(ok)

    def info(self, name, value):
        self.data["info"][name] = value
        text = value if isinstance(value, str) else json.dumps(value)
        print(f"INFO  {name}: {' '.join(text.split())[:300]}", flush=True)
        self.save()


def load_json(path):
    try:
        with open(path) as f:
            return json.load(f)
    except (OSError, ValueError):
        return None


# --- files -------------------------------------------------------------------

def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        while block := f.read(8 << 20):
            h.update(block)
    return h.hexdigest()


def download(url, dest, size):
    """Downloads in chunks, eight at a time. A list beside the file has the
    finished chunks, so a second run continues."""
    chunk = 128 << 20
    part, done_path = dest + ".part", dest + ".done"
    done = set()
    if os.path.exists(part) and os.path.exists(done_path):
        with open(done_path) as f:
            done = {int(x) for x in f.read().split()}
    with open(part, "ab") as f:
        f.truncate(size)
    lock, start, got = threading.Lock(), time.monotonic(), [0]

    def fetch(i):
        first, last = i * chunk, min(size, (i + 1) * chunk) - 1
        for attempt in range(6):
            try:
                # A small file comes whole: Hugging Face gives no parts of those.
                headers = {"Range": f"bytes={first}-{last}"} if size > chunk else {}
                req = urllib.request.Request(url if url.startswith("https://") else "https://huggingface.co/" + url, headers=headers)
                with urllib.request.urlopen(req, timeout=60) as r, open(part, "r+b") as f:
                    if headers and r.status != 206:
                        raise OSError(f"status {r.status} for a part of the file")
                    f.seek(first)
                    n = 0
                    while block := r.read(1 << 20):
                        f.write(block)
                        n += len(block)
                if n != last - first + 1:
                    raise OSError(f"{n} bytes of {last - first + 1}")
                with lock:
                    got[0] += n
                    with open(done_path, "a") as f:
                        f.write(f"{i}\n")
                return
            except OSError as e:  # URLError and timeouts are OSErrors
                if attempt == 5:
                    raise SystemExit(f"download of {os.path.basename(dest)} failed: {e}")
                time.sleep(2 ** attempt)

    todo = [i for i in range((size + chunk - 1) // chunk) if i not in done]
    with cf.ThreadPoolExecutor(8) as pool:
        for n, _ in enumerate(pool.map(fetch, todo), 1):
            if n % 20 == 0 or n == len(todo) > 1:
                rate = got[0] / 1e6 / max(time.monotonic() - start, 0.1)
                print(f"      {n}/{len(todo)} parts, {rate:.0f} MB/s", flush=True)
    os.replace(part, dest)
    os.unlink(done_path)


def cmd_files(a):
    """Gets the files of a build and makes the folder of links to them. A file
    in --have with the same name, here or in the repo, and size is used where it is."""
    build, store = BUILDS[a.build], os.path.join(a.work, "files")
    links = os.path.join(a.work, "links", a.build)
    os.makedirs(store, exist_ok=True)
    known_path = os.path.join(a.work, "files.json")
    known = load_json(known_path) or {}

    def verified(path, sha):
        """Compares the checksum, once for each version of a file."""
        st = os.stat(path)
        stamp = [st.st_size, st.st_mtime_ns, sha]
        if known.get(path) != stamp:
            print(f"      checking {os.path.basename(path)}", flush=True)
            if sha256(path) != sha:
                return False
            known[path] = stamp
            with open(known_path, "w") as f:
                json.dump(known, f, indent=1)
        return True

    have = {}
    if a.have:
        for folder, _, names in os.walk(a.have, followlinks=True):
            for name in names:
                have.setdefault(name, []).append(os.path.join(folder, name))

    by_sha = {sha: p for p, (_, _, sha) in known.items() if os.path.exists(p)}
    found, missing = {}, []
    for name, url, size, sha in build["files"]:
        own = os.path.join(store, name)
        # Its name in the repo can be another one: llama-toolchest keeps that one.
        places = [own, by_sha.get(sha)] + [p for n in dict.fromkeys((os.path.basename(name), os.path.basename(url))) for p in have.get(n, [])]
        for p in filter(None, places):
            if os.path.isfile(p) and os.path.getsize(p) == size and verified(p, sha):
                found[name] = p
                break
        else:
            missing.append((name, url, size, sha))
    need = sum(size for _, _, size, _ in missing)
    free = shutil.disk_usage(store).free
    # Strata writes a prepared copy of a GGUF model, about as large as the file.
    copy = build["files"][0][2] if build["gguf"] else 2 << 30
    if missing and free < need + copy:
        raise SystemExit(f"not enough disk space: {need / 1e9:.0f} GB to download and up to {copy / 1e9:.0f} GB "
                         f"of prepared files, {free / 1e9:.0f} GB free")
    for name, url, size, sha in missing:
        print(f"GET   {name} ({size / 1e9:.2f} GB)", flush=True)
        dest = os.path.join(store, name)
        os.makedirs(os.path.dirname(dest), exist_ok=True)
        download(url, dest, size)
        if not verified(dest, sha):
            os.unlink(dest)
            raise SystemExit(f"{name} has the wrong checksum; it was deleted")
        found[name] = dest
    shutil.rmtree(links, ignore_errors=True)
    for name, path in found.items():
        link = os.path.join(links, name)
        os.makedirs(os.path.dirname(link), exist_ok=True)
        os.symlink(path, link)
    print(f"OK    {a.build}: {len(found)} files, {need / 1e9:.1f} GB downloaded", flush=True)


# --- the card ----------------------------------------------------------------

def nvidia(fields):
    try:
        out = subprocess.run(["nvidia-smi", f"--query-gpu={fields}", "--format=csv,noheader,nounits"],
                             capture_output=True, text=True, timeout=20)
    except (OSError, subprocess.TimeoutExpired):
        return None
    line = out.stdout.strip().splitlines()
    return [x.strip() for x in line[0].split(",")] if out.returncode == 0 and line else None


def radeon():
    """The folder in /sys of the card that ROCR_VISIBLE_DEVICES names."""
    want = os.environ.get("ROCR_VISIBLE_DEVICES", "").removeprefix("GPU-")
    for path in glob.glob("/sys/class/drm/card*/device/unique_id"):
        with open(path) as f:
            if want and f.read().strip() == want:
                return os.path.dirname(path)
    return None


def vram_mib():
    """The memory in use on the card, by every program."""
    if row := nvidia("memory.used"):
        return int(row[0])
    if folder := radeon():
        with open(folder + "/mem_info_vram_used") as f:
            return int(f.read()) >> 20
    return -1


def card():
    if row := nvidia("name,memory.total,driver_version"):
        return dict(name=row[0], vram_mib=int(row[1]), driver=row[2])
    if folder := radeon():
        with open(folder + "/mem_info_vram_total") as f:
            return dict(name="Radeon", vram_mib=int(f.read()) >> 20, driver="amdgpu")
    return None


def libcuda_in_use():
    """The libcuda files that a process of this container has mapped."""
    found = set()
    for path in glob.glob("/proc/[0-9]*/maps"):
        try:
            with open(path) as f:
                found |= {line.split()[-1] for line in f if re.search(r"/libcuda\.so[.\d]*$", line.strip())}
        except OSError:
            pass
    return sorted(found)


# --- Strata ------------------------------------------------------------------

class Strata:
    def __init__(self, a):
        self.a, self.build = a, BUILDS[a.build]
        self.links = os.path.join(a.work, "links", a.build)
        self.key = secrets.token_hex(24)
        self.logs = os.path.join(a.work, "logs")
        os.makedirs(self.logs, exist_ok=True)
        if not os.path.isdir(self.links):
            raise SystemExit(f"no files for {a.build}: run the step 'files' first")

    def env(self, data, **extra):
        env = dict(os.environ, STRATA_INSTALL_DIR=data + "/install", XDG_STATE_HOME=data + "/state",
                   XDG_CONFIG_HOME=data + "/config", HOME=data + "/home", STRATA_NO_AUTO_UPDATE="1",
                   STRATA_UPDATE_CHECK="0", PYTHONNOUSERSITE="1")
        env.update(extra)
        return env

    def scan(self):
        out = subprocess.run([STRATA, "scan", self.links, "--output", "json"], capture_output=True, text=True,
                             timeout=300, env=self.env(os.path.join(self.a.work, "data", "scan")))
        try:
            return [b for b in json.loads(out.stdout).get("builds", []) if b.get("model") == self.build["model"]]
        except ValueError:
            return []

    def prepare(self, name, parallel):
        """Makes the run config. Returns the exit status, the config's path,
        the seconds and the output."""
        data = os.path.join(self.a.work, "data", f"{self.a.build}-{name}")
        shutil.rmtree(data, ignore_errors=True)
        for d in ("install", "state", "config", "home"):
            os.makedirs(os.path.join(data, d))
        store = os.path.join(self.a.work, "prepared")
        os.makedirs(store, exist_ok=True)
        cmd = [PYTHON, "setup.py", "--yes", "--no-start", "--family", self.build["family"], "--model", self.build["model"],
               "--gguf-dir", self.links, "--data-dir", store, "--context", str(self.a.context),
               "--parallel", str(parallel), "--vision", "gpu", "--gpu", str(self.a.gpu)]
        if self.build["gguf"]:
            cmd += ["--mtp", "on", "--mtp-sidecar", os.path.join(self.links, self.build["gguf"])]
        elif self.build["family"].startswith("qwen4"):
            cmd += ["--mtp", "on"]
        start = time.monotonic()
        log = os.path.join(self.logs, f"prepare-{self.a.build}-{name}.txt")
        with open(log, "w") as f:
            try:
                status = subprocess.run(cmd, cwd=ROOT, stdout=f, stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL, timeout=3600,
                                        env=self.env(data, STRATA_CONTROL_INSTALL="1", STRATA_NEED_ENGINE="1", PYTHONPATH=ROOT)).returncode
            except subprocess.TimeoutExpired:
                status = -1
        with open(log, errors="replace") as f:
            out = f.read()
        configs = glob.glob(data + "/install/strata-*.json")
        path = configs[0] if len(configs) == 1 else None
        if path and self.a.gpu:
            # The server sees only its own card, so its number is 0 there.
            config = load_json(path)
            config["gpu"] = 0
            with open(path, "w") as f:
                json.dump(config, f, indent=1)
        return status, path, round(time.monotonic() - start), out

    def serve(self, config, parallel, name):
        data = os.path.dirname(os.path.dirname(config))
        self.log = os.path.join(self.logs, f"serve-{self.a.build}-{name}.txt")
        with open(self.log, "w") as f:
            self.proc = subprocess.Popen(
                [STRATA, "serve", "--profile", config, "--host", "127.0.0.1", "--port", str(self.a.port), "--offline",
                 "--parallel", str(parallel)], stdout=f, stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL,
                env=self.env(data, STRATA_NO_ACQUIRE="1", STRATA_API_KEY=self.key))
        client = Client(f"http://127.0.0.1:{self.a.port}", self.key)
        return client, client.wait_ready(900, lambda: self.proc.poll() is None)

    def stop(self):
        """Asks the server to stop. Returns the exit status and the seconds."""
        start = time.monotonic()
        self.proc.send_signal(signal.SIGTERM)
        try:
            status = self.proc.wait(180)
        except subprocess.TimeoutExpired:
            self.proc.kill()
            status = "killed after 180 s"
        return status, round(time.monotonic() - start, 1)

    def log_end(self, n=6):
        with open(self.log, errors="replace") as f:
            return " | ".join(x.strip() for x in f.read().splitlines()[-n:])


def draft_on(config):
    c = load_json(config) or {}
    return c.get("qwen4_mtp_mode") == "on" or bool({"--mtp", "--draft"} & set(c.get("args", [])))


def same_config(a, b):
    """The fields that differ between two run configs, apart from their folders."""
    def read(path):
        data = os.path.dirname(os.path.dirname(path))
        with open(path) as f:
            return json.loads(f.read().replace(data, "DATA"))
    x, y = read(a), read(b)
    differ = [k for k in sorted(set(x) | set(y)) if x.get(k) != y.get(k)]
    if "args" in differ:
        # Each option with the values after it, as one text.
        p, q = ([o.strip() for o in " ".join(map(str, c["args"])).replace(" --", "\n--").split("\n")] for c in (x, y))
        differ += [f"{' '.join(sorted(set(p) - set(q)))} -> {' '.join(sorted(set(q) - set(p)))}"]
    return differ


def engine_sums():
    files = sorted(p for p in glob.glob("/opt/strata/components/**", recursive=True) if os.path.isfile(p))
    with cf.ThreadPoolExecutor(8) as pool:
        return dict(zip(files, pool.map(sha256, files)))


# --- requests ----------------------------------------------------------------

THINK_OFF = dict(reasoning_effort="none", chat_template_kwargs={"enable_thinking": False})


class Client:
    def __init__(self, base, key=""):
        self.base, self.key, self.model = base, key, "default"

    def request(self, path, body=None, key=None, headers=None, timeout=600):
        h = {"Content-Type": "application/json", **(headers or {})}
        key = self.key if key is None else key
        if key:
            h["Authorization"] = "Bearer " + key
        return urllib.request.urlopen(
            urllib.request.Request(self.base + path, json.dumps(body).encode() if body is not None else None, h), timeout=timeout)

    def call(self, path, body=None, **kw):
        """Returns the status and the answer. Status 0: no answer."""
        try:
            with self.request(path, body, **kw) as r:
                raw, status = r.read(), r.status
        except urllib.error.HTTPError as e:
            raw, status = e.read(), e.code
        except OSError as e:
            return 0, {"error": str(e)}
        try:
            return status, json.loads(raw)
        except ValueError:
            return status, {"text": raw[:300].decode(errors="replace")}

    def wait_ready(self, limit, alive=lambda: True):
        """Returns the seconds until /health is good, or None."""
        start = time.monotonic()
        while time.monotonic() - start < limit and alive():
            status, d = self.call("/health", key="", timeout=5)
            if status == 200 and d.get("status") == "ok" and d.get("loaded", True):
                status, d = self.call("/v1/models")
                if status == 200 and d.get("data"):
                    self.model = d["data"][0]["id"]
                return round(time.monotonic() - start)
            time.sleep(1)
        return None

    def chat(self, content, **kw):
        """Returns the message of the answer and the usage."""
        messages = content if isinstance(content, list) and content and "role" in content[0] else [{"role": "user", "content": content}]
        body = dict(model=self.model, messages=messages, temperature=0, **{"max_tokens": 300, **kw})
        status, d = self.call("/v1/chat/completions", body)
        if status != 200:
            return {"content": f"status {status}: {json.dumps(d)[:300]}", "failed": True}, {}
        return d["choices"][0]["message"], d.get("usage") or {}

    def stream(self, text, max_tokens, on_text=None, **kw):
        """Streams one answer. Returns its times and token counts."""
        body = dict(model=self.model, messages=[{"role": "user", "content": text}], max_tokens=max_tokens, stream=True,
                    stream_options={"include_usage": True}, **{**THINK_OFF, **kw})
        start, first, last, usage, timings, finish = time.monotonic(), None, None, {}, {}, None
        with self.request("/v1/chat/completions", body) as r:
            for line in r:
                if not line.startswith(b"data: ") or line.strip() == b"data: [DONE]":
                    continue
                d, now = json.loads(line[6:]), time.monotonic()
                usage, timings = d.get("usage") or usage, d.get("timings") or timings
                for c in d.get("choices") or []:
                    delta = c.get("delta") or {}
                    finish = c.get("finish_reason") or finish
                    if delta.get("content") or delta.get("reasoning_content"):
                        first, last = first or now, now
                        if on_text:
                            on_text()
        return dict(start=start, first=first, last=last, prompt=usage.get("prompt_tokens", 0), out=usage.get("completion_tokens", 0),
                    cached=max((usage.get("prompt_tokens_details") or {}).get("cached_tokens") or 0, timings.get("cache_n") or 0),
                    finish=finish)


WORDS = ("river stone market engine paper window garden signal copper train letter bridge winter harbor lantern valley "
         "ticket machine forest basket morning circle ladder silver doctor island kitchen mirror pocket").split()


def records(n, seed):
    r = random.Random(seed)
    return [f"Record {i}: the {r.choice(WORDS)} {r.choice(WORDS)} moved {r.randint(10, 99999)} units to the "
            f"{r.choice(WORDS)} at {r.randint(0, 23)}:{r.randint(10, 59)}." for i in range(n)]


def picture():
    """A PNG as a data address: the left half is red, the right half is blue."""
    w = h = 256
    rows = (b"\x00" + b"\xe0\x10\x10" * (w // 2) + b"\x10\x20\xe0" * (w // 2)) * h

    def part(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))
    png = (b"\x89PNG\r\n\x1a\n" + part(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)) + part(b"IDAT", zlib.compress(rows)) + part(b"IEND", b""))
    return "data:image/png;base64," + base64.b64encode(png).decode()


def check_answers(res, c, a):
    """The checks of the API, on a server that takes two requests at a time."""
    status, _ = c.call("/v1/chat/completions", dict(model=c.model, messages=[{"role": "user", "content": "Hi"}], max_tokens=4), key="wrong")
    res.check("a wrong key gives 401", status == 401, f"status {status}")

    m, _ = c.chat("What is the capital of Australia? Answer with one word.", **THINK_OFF)
    res.check("chat, thinking off", "canberra" in (m.get("content") or "").lower() and not m.get("reasoning_content"), m.get("content"))
    m, _ = c.chat("A farmer has 17 sheep. All but 9 run away. How many are left?", max_tokens=3000, reasoning_effort="low")
    res.check("chat, thinking on", "9" in (m.get("content") or "") and bool(m.get("reasoning_content")),
              f"{m.get('content')} / {len(m.get('reasoning_content') or '')} characters of thinking")

    tool = {"type": "function", "function": {"name": "get_weather", "description": "Weather for a city", "parameters": {
        "type": "object", "properties": {"city": {"type": "string"}}, "required": ["city"]}}}
    ask = [{"role": "user", "content": "What is the weather in Oslo? Use the tool."}]
    m, _ = c.chat(ask, tools=[tool], **THINK_OFF)
    calls = m.get("tool_calls") or []
    try:
        good = json.loads(calls[0]["function"]["arguments"])["city"].startswith("Oslo")
    except (IndexError, KeyError, ValueError, AttributeError):
        good = False
    res.check("tool call", good, calls or m.get("content"))
    if good:
        ask += [m, {"role": "tool", "tool_call_id": calls[0]["id"], "content": '{"temp_c": -14, "sky": "snow"}'}]
        m, _ = c.chat(ask, tools=[tool], **THINK_OFF)
        res.check("answer after the tool result", "14" in (m.get("content") or ""), m.get("content"))

    m, _ = c.chat([{"type": "text", "text": "Which two colours are in this picture?"},
                   {"type": "image_url", "image_url": {"url": picture()}}], **THINK_OFF)
    text = (m.get("content") or "").lower()
    res.check("image", "red" in text and "blue" in text and not m.get("failed"), m.get("content"))

    status, d = c.call("/v1/messages", dict(model=c.model, max_tokens=60, thinking={"type": "disabled"}, messages=[
        {"role": "user", "content": "What is 6 times 7? Answer with the number."}]), headers={"x-api-key": c.key, "anthropic-version": "2023-06-01"})
    res.check("/v1/messages", status == 200 and "42" in json.dumps(d.get("content")), d.get("content") or d)

    # Both stream at the same time: each has text while the other one runs.
    out = {}
    threads = [threading.Thread(target=lambda n=n, q=q: out.__setitem__(n, try_stream(c, q, 300))) for n, q in
               enumerate(("Write 200 words about lighthouses.", "Write 200 words about bicycles."))]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    x, y = out[0], out[1]
    if "error" in x or "error" in y:
        res.check("two requests at the same time", False, (x, y))
    else:
        together = min(x["last"], y["last"]) - max(x["first"], y["first"])
        res.check("two requests at the same time", together > 0.5, f"{together:.1f} s together, {speed_of(x)} and {speed_of(y)} tokens/s")

    # A fact in the middle of a long prompt. The size of a record is measured first.
    _, usage = c.chat("\n".join(records(200, 1)), max_tokens=1, **THINK_OFF)
    each = usage.get("prompt_tokens", 0) / 200 or 29.3
    want = a.long_prompt or min(100000, a.context * 3 // 4)
    lines = records(int(want / each), a.seed)
    lines.insert(len(lines) // 2, "Note: the access word of the blue archive is marzipan-4417.")
    start = time.monotonic()
    m, usage = c.chat("\n".join(lines) + "\n\nWhat is the access word of the blue archive? Answer with only the word.", max_tokens=40, **THINK_OFF)
    res.check(f"a fact in a long prompt of {want} tokens", "marzipan-4417" in (m.get("content") or "") and usage.get("prompt_tokens", 0) > 0.9 * want,
              f"{usage.get('prompt_tokens')} tokens, {time.monotonic() - start:.0f} s, answer {m.get('content')}")


def try_stream(c, *args, **kw):
    try:
        r = c.stream(*args, **kw)
        return r if r["first"] else dict(error="no text")
    except (OSError, ValueError) as e:
        body = e.read()[:300].decode(errors="replace") if isinstance(e, urllib.error.HTTPError) else ""
        return dict(error=f"{e} {body}".strip())


def speed_of(r):
    return round((r["out"] - 1) / (r["last"] - r["first"]), 1) if r["last"] > r["first"] else 0


CASES = {  # name: records before the question, question, tokens of the answer, about this many tokens in the prompt
    "prose": (0, "Write a detailed story about a lighthouse keeper who finds an old radio. Use at least 600 words.", 500, 100),
    "code": (0, "Write a complete Python class for an LRU cache with a time limit for each entry, thread safety, statistics and unit tests.", 500, 100),
    "read_9k": (330, "Summarise the kinds of information in these records in about 200 words.", 60, 9600),
    "read_38k": (1320, "Summarise the kinds of information in these records in about 200 words.", 60, 38600),
    "read_120k": (4100, "Summarise the kinds of information in these records in about 200 words.", 60, 120200),
}


def measure_speed(res, c, a):
    """Three runs after a warm-up; the result is the median. A case counts the
    speed of writing, or the speed of reading when it has records. Each run
    has another text, so that no cache helps."""
    for name, (n, question, tokens, size) in CASES.items():
        if size + tokens > a.context:
            print(f"SKIP  {name}: {size} tokens do not fit in a context of {a.context}", flush=True)
            continue
        values, notes = [], []
        for run in range(a.runs + 1):
            seed = f"{a.seed}-{name}-{run}"
            text = f"Session {seed}.\n" + ("\n".join(records(n, seed)) + "\n\n" if n else "") + question
            r = try_stream(c, text, tokens, temperature=0.7, top_p=0.95, top_k=20)
            if "error" in r:
                notes.append(r["error"])
                break
            if r["cached"] > r["prompt"] / 10 and n:
                notes.append(f"{r['cached']} of {r['prompt']} tokens came from a cache")
            if run:
                values.append(speed_of(r) if not n else r["prompt"] / (r["first"] - r["start"]))
        if values and not notes:
            res.data["speed"][name] = round(statistics.median(values), 1)
            print(f"SPEED {name}: {res.data['speed'][name]} tokens/s, runs {[round(v) for v in values]}", flush=True)
            res.save()
        else:
            res.check(f"speed of {name}", False, notes)


# --- the steps ---------------------------------------------------------------

def check_offline(res):
    """The server must not reach the internet, by address or by name."""
    try:
        # Port 80: some networks refuse 443 of public name servers, and then
        # this check would pass with internet too.
        socket.create_connection(("1.1.1.1", 80), timeout=4).close()
        reached = True
    except OSError:
        reached = False
    res.check("no connection to 1.1.1.1", not reached)
    socket.setdefaulttimeout(10)
    try:
        answer = socket.getaddrinfo("huggingface.co", 443)[0][4][0]
    except OSError:
        answer = None
    res.check("no address for huggingface.co", answer is None)
    socket.setdefaulttimeout(None)


def cmd_strata(a):
    res, s = Results(a.work, f"strata:{a.build}"), Strata(a)
    res.info("card", card())
    res.info("context", a.context)
    if a.offline:
        check_offline(res)
    before_mib, sums = vram_mib(), engine_sums()
    res.info("vram before, MiB", before_mib)

    builds = s.scan()
    b = builds[0] if len(builds) == 1 else {}
    needed = [m["name"] for m in b.get("missing", []) if not m.get("optional")]
    res.check("scan recognises the files", bool(b) and b.get("can_start") and not needed, f"{b.get('family')} {b.get('model')}, missing {needed}")

    status, config, seconds, out = s.prepare("two", 2)
    ok = res.check("prepare", status == 0 and config, f"status {status}, {seconds} s" + ("" if config else ": " + out[-400:]))
    if not ok:
        return
    res.check("the draft model is on", draft_on(config))
    res.info("run config", load_json(config))

    c, seconds = s.serve(config, 2, "two")
    try:
        if not res.check("serve answers /health", seconds is not None, f"{seconds} s" if seconds is not None else s.log_end()):
            return
        res.info("load time, s", seconds)
        res.info("vram loaded, MiB", vram_mib())
        check_answers(res, c, a)
        if nvidia("name"):
            driver, libs = nvidia("driver_version")[0], libcuda_in_use()
            res.check("libcuda is the host's", bool(libs) and all(os.path.realpath(p).endswith("." + driver) for p in libs), f"{libs}, driver {driver}")

        # An update prepares while the old server still has the card's memory.
        status, second, seconds, out = s.prepare("busy", 2)
        differ = same_config(config, second) if status == 0 and second else ["no run config: " + out[-300:]]
        res.check("the same run config while the card is in use", not differ, f"{seconds} s" + (f", different: {differ}" if differ else ""))

        # Stop during an answer.
        got, result = threading.Event(), {}
        t = threading.Thread(target=lambda: result.update(try_stream(c, "Write a story of 1500 words about a train.", 1500, got.set)))
        t.start()
        got.wait(60)
        time.sleep(0.5)
        running = t.is_alive()
        status, seconds = s.stop()
        t.join(30)
        res.check("stop during an answer", running and status == 0,
                  f"status {status}, {seconds} s, " + (f"answer ends with '{result.get('finish')}' after {result.get('out')} tokens" if "error" not in result else "answer cut: " + result["error"]))
        used = wait_vram(before_mib)
        res.check("the VRAM is free again", used - before_mib < 300, f"{used} MiB")
    finally:
        if s.proc.poll() is None:
            s.stop()

    # The speed of one request at a time, as the comparison with llama.cpp has it.
    if a.runs:
        status, config, seconds, out = s.prepare("one", 1)
        if res.check("prepare for one request at a time", status == 0 and config, f"status {status}, {seconds} s"):
            c, seconds = s.serve(config, 1, "one")
            try:
                if res.check("serve for the speed", seconds is not None, f"{seconds} s" if seconds is not None else s.log_end()):
                    res.info("vram for the speed, MiB", vram_mib())
                    measure_speed(res, c, a)
            finally:
                if s.proc.poll() is None:
                    s.stop()
            wait_vram(before_mib)
    after = engine_sums()
    res.check("the engine files did not change", after == sums, f"{len(sums)} files")


def wait_vram(before):
    for _ in range(20):
        used = vram_mib()
        if used - before < 300:
            break
        time.sleep(1)
    return used


def cmd_nogpu(a):
    res, s = Results(a.work, f"nogpu:{a.build}"), Strata(a)
    status, config, seconds, out = s.prepare("nogpu", 2)
    res.info("prepare without a GPU", f"status {status}, {seconds} s, run config: {'yes' if config else 'no'}")
    res.info("last lines", " | ".join(x.strip() for x in out.splitlines() if x.strip())[-600:])


def cmd_speed(a):
    res = Results(a.work, f"{a.label}:{a.build}")
    c = Client(a.url.rstrip("/"))
    seconds = c.wait_ready(a.wait)
    if seconds is None:
        res.info("server", "not ready; its settings may not fit on this card")
        sys.exit(3)
    res.info("vram, MiB", vram_mib())
    measure_speed(res, c, a)


def cmd_report(a):
    data = load_json(os.path.join(a.work, "result.json")) or {}
    failed = [(k, c["name"]) for k, v in data.items() for c in v["checks"] if not c["ok"]]
    print("\n" + "".join(f"{h:>13}" if i else f"{h:<30}" for i, h in enumerate(["tokens/s", *CASES])))
    for section, v in data.items():
        if v["speed"]:
            print(f"{section:<30}" + "".join(f"{v['speed'].get(n, '-'):>13}" for n in CASES))
    for build in BUILDS:
        ours = data.get(f"strata:{build}", {}).get("speed", {})
        theirs = [v["speed"] for k, v in data.items() if k.startswith("llama.cpp-") and k.endswith(":" + build) and v["speed"]]
        if not ours or not theirs:
            continue
        # The faster of the KV cache types, by prose: one setting for all cases.
        best = max(theirs, key=lambda s: s.get("prose", 0))
        ratios = {n: round(ours[n] / best[n], 2) for n in ("prose", "code", "read_38k") if ours.get(n) and best.get(n)}
        good = len(ratios) == 3 and max(ratios.values()) >= 1.2 and min(ratios.values()) >= 1
        print(f"\n{build}: Strata against llama.cpp {ratios} -> {'fast enough' if good else 'NOT fast enough'} for the rule of the plan")
    checks = sum(len(v["checks"]) for v in data.values())
    print(f"\n{checks - len(failed)} of {checks} checks passed" + "".join(f"\n  FAIL {k}: {n}" for k, n in failed))
    sys.exit(1 if failed else 0)


def main():
    p = argparse.ArgumentParser(description="Checks Strata's image without llama-toolchest.")
    p.add_argument("step", choices=["files", "strata", "nogpu", "speed", "report"])
    p.add_argument("--build", choices=list(BUILDS))
    p.add_argument("--work", default="/work", help="the folder for files and results")
    p.add_argument("--have", help="files: a folder with models that are already here")
    p.add_argument("--gpu", type=int, default=0, help="the number of the card for prepare")
    p.add_argument("--context", type=int, default=131072)
    p.add_argument("--port", type=int, default=PORT, help="strata: the server's port")
    p.add_argument("--long-prompt", type=int, default=0, help="tokens; default 100000, or 75%% of the context when that is less")
    p.add_argument("--runs", type=int, default=3, help="runs for each speed; 0 leaves the speed out")
    p.add_argument("--seed", type=int, default=int(time.time()), help="the same number gives two servers the same prompts")
    p.add_argument("--offline", action="store_true", help="strata: check that there is no internet")
    p.add_argument("--url", help="speed: the server's address")
    p.add_argument("--label", default="llama.cpp", help="speed: the name in the results")
    p.add_argument("--wait", type=int, default=600, help="speed: seconds to wait for the server")
    a = p.parse_args()
    if a.step != "report" and not a.build:
        p.error("--build is needed")
    if a.step == "speed" and not a.url:
        p.error("--url is needed")
    {"files": cmd_files, "strata": cmd_strata, "nogpu": cmd_nogpu, "speed": cmd_speed, "report": cmd_report}[a.step](a)


if __name__ == "__main__":
    main()
