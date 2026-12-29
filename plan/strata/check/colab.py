#!/usr/bin/env python3
"""Checks Strata's image on a Google Colab machine, which has no Docker.

It downloads the two images from ghcr.io, unpacks the programs into folders, and
runs the steps of inside.py, as run.sh does on the other machines. It needs root
and changes the machine, so use it only on a machine that is deleted afterwards.
See README.md.

  python3 colab.py [--build B]... [--context N] [--runs N] [--no-llama]
"""
import argparse
import array
import concurrent.futures as cf
import fcntl
import glob
import json
import os
import resource
import shutil
import signal
import socket
import struct
import subprocess
import sys
import tarfile
import time
import urllib.error
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import inside

LLAMA_ROOT = "/opt/llama-image"
NCCL = "usr/lib/x86_64-linux-gnu/libnccl.so"
MANIFESTS = ", ".join(("application/vnd.oci.image.index.v1+json", "application/vnd.docker.distribution.manifest.list.v2+json",
                       "application/vnd.oci.image.manifest.v1+json", "application/vnd.docker.distribution.manifest.v2+json"))
# Shared libraries that the images install with apt, and their packages.
LIBRARIES = {"libgomp.so.1": "libgomp1", "libatomic.so.1": "libatomic1", "libnuma.so.1": "libnuma1", "libz.so.1": "zlib1g",
             "libssl.so.3": "libssl3t64", "libcurl.so.4": "libcurl4t64"}


# --- images ------------------------------------------------------------------

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *_):
        return None


class Registry:
    """Reads one public image from ghcr.io."""

    def __init__(self, image):
        name, _, self.tag = image.removeprefix("ghcr.io/").partition(":")
        self.base = f"https://ghcr.io/v2/{name}/"
        with urllib.request.urlopen(f"https://ghcr.io/token?scope=repository:{name}:pull", timeout=60) as r:
            self.auth = {"Authorization": "Bearer " + json.load(r)["token"]}

    def json(self, path):
        with urllib.request.urlopen(self.blob_url(path) or urllib.request.Request(
                self.base + path, headers={**self.auth, "Accept": MANIFESTS}), timeout=60) as r:
            return json.load(r)

    def blob_url(self, path):
        """The storage address of a blob. The token must not go there."""
        try:
            urllib.request.build_opener(NoRedirect).open(
                urllib.request.Request(self.base + path, headers={**self.auth, "Accept": MANIFESTS}), timeout=60).close()
        except urllib.error.HTTPError as e:
            if e.code in (301, 302, 303, 307, 308):
                return e.headers["Location"]
            raise
        return None


def unpack(image, dest, prefixes, cache):
    """Unpacks the files below the prefixes to dest. Returns the image's settings."""
    reg = Registry(image)
    manifest = reg.json("manifests/" + reg.tag)
    if "manifests" in manifest:
        digest = next(m["digest"] for m in manifest["manifests"] if m["platform"].get("architecture") == "amd64" and m["platform"].get("os") == "linux")
        manifest = reg.json("manifests/" + digest)
    config = reg.json("blobs/" + manifest["config"]["digest"])
    env = dict(x.split("=", 1) for x in config["config"]["Env"])
    version = (config["config"].get("Labels") or {}).get("org.opencontainers.image.version", "")
    mark = os.path.join(cache, image.replace("/", "_") + ".unpacked")
    print(f"IMAGE {image}, version {version}, {sum(x['size'] for x in manifest['layers']) / 1e9:.1f} GB", flush=True)
    if inside.load_json(mark) == manifest["config"]["digest"]:
        return env, version
    count = 0
    for layer in manifest["layers"]:
        digest, size = layer["digest"], layer["size"]
        path = os.path.join(cache, digest.removeprefix("sha256:"))
        url = reg.blob_url("blobs/" + digest)
        if not url:
            raise SystemExit("ghcr.io gave no download address for a layer")
        inside.download(url, path, size)
        if inside.sha256(path) != digest.removeprefix("sha256:"):
            raise SystemExit(f"a layer of {image} has the wrong checksum")
        with tarfile.open(path, "r|gz") as tar:
            for member in tar:
                name = member.name.removeprefix("./")
                if not name.startswith(prefixes):
                    continue
                folder, base = os.path.split(name)
                if base.startswith(".wh."):  # this layer deletes a file of an earlier one
                    gone = os.path.join(dest, folder, base.removeprefix(".wh."))
                    shutil.rmtree(gone) if os.path.isdir(gone) and not os.path.islink(gone) else os.path.lexists(gone) and os.unlink(gone)
                    continue
                tar.extract(member, dest, filter="tar")
                count += 1
        os.unlink(path)
    print(f"OK    {count} files unpacked", flush=True)
    with open(mark, "w") as f:
        json.dump(manifest["config"]["digest"], f)
    return env, version


# --- the machine -------------------------------------------------------------

def install_libraries():
    known = subprocess.run(["ldconfig", "-p"], capture_output=True, text=True).stdout
    missing = [package for lib, package in LIBRARIES.items() if lib + " " not in known]
    if missing:
        print("APT   " + " ".join(missing), flush=True)
        quiet = dict(stdout=subprocess.DEVNULL, env=dict(os.environ, DEBIAN_FRONTEND="noninteractive"))
        subprocess.run(["apt-get", "update"], check=True, **quiet)
        subprocess.run(["apt-get", "install", "-y", "--no-install-recommends", *missing], check=True, **quiet)


def missing_libraries(folder, env):
    """The shared libraries that the programs below a folder do not find."""
    found = set()
    for path in glob.glob(folder + "/**", recursive=True):
        if os.path.isfile(path) and (".so" in os.path.basename(path) or os.access(path, os.X_OK)):
            out = subprocess.run(["ldd", path], capture_output=True, text=True, env=env).stdout
            found |= {line.split()[0] for line in out.splitlines() if "not found" in line}
    return sorted(found)


def driver_folder():
    """The folder of the host's libcuda. Colab has it outside of the usual places."""
    folders = os.environ.get("LD_LIBRARY_PATH", "").split(":") + ["/usr/lib64-nvidia", "/usr/lib/x86_64-linux-gnu"]
    return next((f for f in folders if f and os.path.exists(f + "/libcuda.so.1")), None)


def no_network():
    """The command that starts a program without a network, or nothing when this
    machine does not allow it."""
    for cmd in (["unshare", "-n"], ["unshare", "-r", "-n"]):
        full = [*cmd, sys.executable, os.path.abspath(__file__), "--loopback"]
        if subprocess.run([*full, "true"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0:
            return full
    return []


def loopback(command):
    """Runs in the new network: turns on 127.0.0.1 there, then starts the command."""
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as s:
        request = array.array("B", struct.pack("16sH14x", b"lo", 0x1 | 0x40))  # up, running
        fcntl.ioctl(s, 0x8914, request)  # SIOCSIFFLAGS
    os.execvp(command[0], command)


def free_port():
    """Colab's own programs use some ports, 8080 too."""
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def machine():
    with open("/proc/meminfo") as f:
        ram = int(f.readline().split()[1]) >> 20
    with open("/etc/os-release") as f:
        system = next(x.split("=", 1)[1].strip().strip('"') for x in f if x.startswith("PRETTY_NAME"))
    return dict(system=system, ram_gib=ram, cpus=os.cpu_count(), release=os.environ.get("COLAB_RELEASE_TAG", ""))


# --- the run -----------------------------------------------------------------

def main():
    p = argparse.ArgumentParser(description="Checks Strata's image on a Google Colab machine.")
    p.add_argument("--image", default="0.2.44-cuda13", help="the tag of ghcr.io/niko1221/strata")
    p.add_argument("--llama-image", default="ghcr.io/ggml-org/llama.cpp:server-cuda13")
    p.add_argument("--build", action="append", choices=list(inside.BUILDS), help="default: ud-iq3_xxs and balanced")
    p.add_argument("--context", type=int, default=131072)
    p.add_argument("--long-prompt", type=int, default=0)
    p.add_argument("--runs", type=int, default=3)
    p.add_argument("--work", default="/content/strata-check")
    p.add_argument("--no-llama", action="store_true", help="leave out the comparison with llama.cpp")
    p.add_argument("--unpack-only", action="store_true", help="only unpack the images and test that the programs start")
    a = p.parse_args()
    if os.geteuid() != 0:
        raise SystemExit("this needs root, on a machine that you delete afterwards")
    # An L4 has 22.5 GiB. UD-IQ4_XS needs more than that in llama.cpp with this context.
    builds = a.build or ["ud-iq3_xxs", "balanced"]
    logs = os.path.join(a.work, "logs")
    os.makedirs(logs, exist_ok=True)

    # A clean start: a program of an earlier run may still have the card.
    subprocess.run(["pkill", "-f", "/opt/strata/terminal|" + LLAMA_ROOT], stderr=subprocess.DEVNULL)
    if os.path.exists(a.work + "/result.json"):
        os.unlink(a.work + "/result.json")

    smi = shutil.which("nvidia-smi")
    card = inside.card()
    libcuda = driver_folder()
    if not a.unpack_only and not (smi and card and libcuda):
        raise SystemExit("this machine has no NVIDIA card: start the session with --gpu L4")
    res = inside.Results(a.work, "machine")
    res.info("machine", machine())
    res.info("card", card)

    install_libraries()
    if libcuda:
        with open("/etc/ld.so.conf.d/strata-check.conf", "w") as f:
            f.write(libcuda + "\n")
        subprocess.run(["ldconfig"], check=True)
    try:
        resource.setrlimit(resource.RLIMIT_MEMLOCK, (resource.RLIM_INFINITY,) * 2)
    except (OSError, ValueError):
        res.info("locked memory", f"limit {resource.getrlimit(resource.RLIMIT_MEMLOCK)[1]}")

    # Both images at the same time, before anything is measured.
    llama = not a.no_llama and a.runs > 0
    with cf.ThreadPoolExecutor(2) as pool:
        jobs = [pool.submit(unpack, "ghcr.io/niko1221/strata:" + a.image, "/", ("opt/strata/", "usr/local/bin/strata"), a.work)]
        if llama:
            jobs.append(pool.submit(unpack, a.llama_image, LLAMA_ROOT, ("app/", "usr/local/cuda", NCCL), a.work))
        unpacked = [job.result() for job in jobs]
    env, version = unpacked[0]
    res.info("Strata image", f"{a.image}, version {version}")
    # The image's settings, and nothing of Colab's own ones.
    if smi:
        env["PATH"] += ":" + os.path.dirname(smi)
    if libcuda:
        env["LD_LIBRARY_PATH"] = libcuda
    if llama:
        lenv, version = unpacked[1]
        res.info("llama.cpp image", f"{a.llama_image}, version {version}")
        cuda = os.path.dirname(glob.glob(LLAMA_ROOT + "/usr/local/cuda-*/targets/x86_64-linux/lib/libcudart.so.*")[0])
        lenv.update(PATH=env["PATH"], HOME="/root", LD_LIBRARY_PATH=":".join(filter(None, [LLAMA_ROOT + "/app", cuda, f"{LLAMA_ROOT}/{os.path.dirname(NCCL)}", libcuda])))

    # Without one of its libraries, llama.cpp would run on the CPU and say nothing.
    missing = missing_libraries("/opt/strata/components", env) + (missing_libraries(LLAMA_ROOT + "/app", lenv) if llama else [])
    if not libcuda:
        missing = [x for x in missing if not x.startswith("libcuda.so")]
    if not res.check("all shared libraries are here", not missing, missing or ""):
        raise SystemExit(1)

    offline = no_network()
    res.info("Strata runs without a network", "yes" if offline else "no, this machine does not allow it")

    python = [inside.PYTHON, "-I", os.path.join(HERE, "inside.py")]
    common = ["--work", a.work, "--context", str(a.context), "--seed", str(int(time.time()))]
    if a.unpack_only:
        subprocess.run([*offline, *python, "--help"], env=env, check=True, stdout=subprocess.DEVNULL)
        subprocess.run([*offline, inside.STRATA, "--help"], env=env, check=True, stdout=subprocess.DEVNULL)
        if llama:
            subprocess.run([LLAMA_ROOT + "/app/llama-server", "--version"], env=lenv, cwd=LLAMA_ROOT + "/app", check=True)
        print("OK    the programs start", flush=True)
        return

    # The clocks and the power during the run: some Colab machines are slow.
    with open(logs + "/gpu.csv", "w") as f:
        watch = subprocess.Popen([smi, "--query-gpu=timestamp,clocks.sm,clocks.mem,power.draw,temperature.gpu,utilization.gpu,memory.used",
                                  "--format=csv", "-l", "5"], stdout=f, stderr=subprocess.DEVNULL)
    server = None
    try:
        for build in builds:
            print(f"== {build}: files", flush=True)
            subprocess.run([*python, "files", "--build", build, *common], env=env, check=True)
            print(f"== {build}: Strata", flush=True)
            subprocess.run([*offline, *python, "strata", "--build", build, "--port", str(free_port()), "--long-prompt", str(a.long_prompt), "--runs", str(a.runs),
                            *(["--offline"] if offline else []), *common], env=env)
            if not llama or not inside.BUILDS[build]["gguf"]:
                continue
            links = os.path.join(a.work, "links", build)
            before = inside.wait_vram(0)
            # llama.cpp's own fit keeps 1 GiB of the card free, and moves experts to the
            # CPU for it. So the first try has the whole model on the card.
            loaded = False
            for kv, place in ((k, p) for k in ("q8_0", "f16") for p in ("--fit off -ngl all", "--fit on")):
                label = f"llama.cpp-{kv}" + ("-fit" if place == "--fit on" else "")
                if place == "--fit on" and loaded:
                    continue
                port, log = str(free_port()), f"{logs}/{label.replace('llama.cpp', 'llama-' + build)}.txt"
                print(f"== {build}: llama.cpp, KV cache {kv}, {place}", flush=True)
                with open(log, "w") as f:
                    # The same options as in run.sh.
                    server = subprocess.Popen(
                        [LLAMA_ROOT + "/app/llama-server", "--host", "127.0.0.1", "--port", port,
                         "-m", os.path.join(links, inside.BUILDS[build]["gguf"]), "--mmproj", links + "/" + inside.BUILDS[build]["mmproj"],
                         "-c", str(a.context), "-np", "1", "-b", "2048", "-ub", "1024", "-fa", "on", "-ctk", kv, "-ctv", kv, *place.split(), "--jinja",
                         "--spec-type", "draft-mtp,ngram-map-k", "--spec-draft-n-max", "3", "--spec-ngram-map-k-size-n", "6",
                         "--spec-ngram-map-k-size-m", "48", "--spec-ngram-map-k-min-hits", "1"],
                        stdout=f, stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL, env=lenv, cwd=LLAMA_ROOT + "/app")
                client = inside.Client(f"http://127.0.0.1:{port}")
                loaded = client.wait_ready(900, lambda: server.poll() is None) is not None
                if not loaded:
                    print("llama.cpp did not start:", flush=True)
                    subprocess.run(["tail", "-5", log])
                elif res.check(f"llama.cpp uses the card, KV cache {kv}", inside.vram_mib() - before > 4096, f"{inside.vram_mib()} MiB in use"):
                    subprocess.run([*python, "speed", "--build", build, "--url", client.base, "--label", label,
                                    "--runs", str(a.runs), *common], env=env)
                stop(server)
                inside.wait_vram(before)
    finally:
        if server:
            stop(server)
        watch.terminate()
        subprocess.run([*python, "report", *common], env=env)
        with tarfile.open(a.work + "/results.tar.gz", "w:gz") as tar:
            for name in ("result.json", "logs"):
                tar.add(os.path.join(a.work, name), name)
        print(f"== results in {a.work}/results.tar.gz", flush=True)


def stop(server):
    if server.poll() is None:
        server.send_signal(signal.SIGTERM)
        try:
            server.wait(30)
        except subprocess.TimeoutExpired:
            server.kill()
            server.wait()


if __name__ == "__main__":
    if sys.argv[1:2] == ["--loopback"]:
        loopback(sys.argv[2:])
    main()
