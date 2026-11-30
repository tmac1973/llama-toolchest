"""Field test of video continuation (#740) against a running toolchest.

Usage: python3 fieldtest.py BASE MODEL PART [args]
Parts: chain, image, refusals, cancel, delete, continue <id>
"""
import base64, json, sys, time, urllib.request, urllib.error

B, M, PART = sys.argv[1], sys.argv[2], sys.argv[3]
SIZE, FRAMES = "768x512", 97


def call(method, path, body=None):
    r = urllib.request.Request(B + path, method=method, data=json.dumps(body).encode() if body is not None else None,
                               headers={"Content-Type": "application/json", "Accept": "application/json"})
    try:
        with urllib.request.urlopen(r, timeout=120) as f:
            raw = f.read()
            return f.status, json.loads(raw) if raw else {}
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw)
        except Exception:
            return e.code, {"raw": raw[:200].decode(errors="replace")}


def submit(body):
    code, j = call("POST", "/v1/videos/jobs", dict({"model": M, "size": SIZE, "frames": FRAMES, "fps": 24}, **body))
    if code != 202:
        print("  refused:", code, j)
        return None
    return j["id"]


def wait(jid, label):
    t0 = time.time()
    while True:
        _, s = call("GET", "/v1/videos/jobs/" + jid)
        if s["status"] in ("succeeded", "failed", "cancelled"):
            break
        time.sleep(2)
    v = s.get("video") or {}
    print(f"  {label}: {jid} {s['status']} {round(time.time() - t0)} s frames={v.get('frames')} segment={v.get('segment_frames')} {s.get('error', '')[:160]}", flush=True)
    return s


def save(s, name):
    urllib.request.urlretrieve(B + s["video"]["url"], f"/tmp/ft-{name}.avi")


WALK_A = ("A man in a bright yellow jacket walks steadily from the left side of the frame toward the right along a park path, static camera, wide shot, "
          "green lawn and trees behind him. As he walks he talks to himself in a clear voice: 'I think I left the keys somewhere near the old fountain, "
          "I really need to find them before it gets dark.'")
WALK_B = ("The man in the bright yellow jacket keeps walking steadily toward the right along the park path at the same pace, static camera, wide shot, "
          "green lawn and trees behind him. He finishes his sentence and keeps talking in the same clear voice: '...before it gets dark. "
          "Maybe they fell out of my pocket when I sat down on that bench.'")
WALK_C = ("The man in the bright yellow jacket keeps walking steadily toward the right along the park path at the same pace, static camera, wide shot, "
          "green lawn and trees behind him. He keeps talking in the same clear voice: '...when I sat down on that bench. Let me check over there.'")

if PART == "chain":
    a = wait(submit({"prompt": WALK_A, "seed": 42, "keep_latent": True}), "kept text")
    b = wait(submit({"prompt": WALK_B, "seed": 43, "continue_from": a["id"]}), "continue 1")
    c = wait(submit({"prompt": WALK_C, "seed": 45, "continue_from": b["id"]}), "continue 2")
    save(c, "chain")
    print("chain ids:", a["id"], b["id"], c["id"])

elif PART == "image":
    img = base64.b64encode(open(sys.argv[4], "rb").read()).decode()
    a = wait(submit({"prompt": "The man in the bright yellow jacket turns around and walks back toward the left along the park path, static camera. "
                               "He says: 'No, they are not here. Maybe I dropped them by the gate.'", "seed": 7, "keep_latent": True, "start_image": img}), "kept image")
    b = wait(submit({"prompt": "The man in the bright yellow jacket keeps walking toward the left along the park path at the same pace, static camera. "
                               "He says: '...maybe I dropped them by the gate. I will look there first.'", "seed": 8, "continue_from": a["id"]}), "continue")
    save(b, "image")

elif PART == "refusals":
    kept = wait(submit({"prompt": "a red ball rolls across a wooden floor", "seed": 3, "keep_latent": True, "frames": 33}), "kept for refusals")
    img = "data:image/png;base64," + base64.b64encode(open(sys.argv[4], "rb").read()).decode()
    k = kept["id"]
    cases = [
        ("end image with keep", {"keep_latent": True, "start_image": img, "end_image": img}),
        ("start image on a continuation", {"continue_from": k, "start_image": img, "frames": 33}),
        ("other fps", {"continue_from": k, "fps": 16, "frames": 33}),
        ("other size", {"continue_from": k, "size": "1280x720", "frames": 33}),
        ("overlap without continue", {"keep_latent": True, "overlap_frames": 9}),
        ("overlap not 1+8k", {"continue_from": k, "overlap_frames": 20}),
        ("overlap not below frames", {"continue_from": k, "overlap_frames": 33, "frames": 33}),
        ("webm with keep", {"keep_latent": True, "output_format": "webm"}),
        ("avi without keep", {"output_format": "avi"}),
        ("unknown source", {"continue_from": "0000000000000000"}),
    ]
    for label, body in cases:
        code, j = call("POST", "/v1/videos/jobs", dict({"model": M, "size": SIZE, "fps": 24, "prompt": "x"}, **body))
        e = j.get("error") or {}
        print(f"  {label}: {code} {e.get('code')} - {e.get('message', j)[:120] if isinstance(e, dict) else e}")
    # A source that is still queued or running.
    q = submit({"prompt": "a red ball", "seed": 4, "keep_latent": True, "frames": 33})
    code, j = call("POST", "/v1/videos/jobs", {"model": M, "size": SIZE, "fps": 24, "frames": 33, "prompt": "x", "continue_from": q})
    print(f"  source still running: {code} {(j.get('error') or {}).get('code')}")
    wait(q, "that source")
    # A normal job cannot be continued.
    n = wait(submit({"prompt": "a red ball", "seed": 5, "frames": 33}), "normal job")
    code, j = call("POST", "/v1/videos/jobs", {"model": M, "size": SIZE, "fps": 24, "frames": 33, "prompt": "x", "continue_from": n["id"]})
    print(f"  continue a normal job: {code} {(j.get('error') or {}).get('code')} format of normal job: {n['video']['format']}")
    if len(sys.argv) > 5:
        code, j = call("POST", "/v1/videos/jobs", {"model": sys.argv[5], "prompt": "x", "keep_latent": True})
        print(f"  keep on {sys.argv[5]}: {code} {(j.get('error') or {}).get('code')}")

elif PART == "cancel":
    k = wait(submit({"prompt": "a red ball rolls across a wooden floor", "seed": 9, "keep_latent": True}), "kept for cancel")
    jid = submit({"prompt": "the red ball keeps rolling", "seed": 10, "continue_from": k["id"]})
    t0 = time.time()
    while True:
        _, s = call("GET", "/v1/videos/jobs/" + jid)
        p = s.get("progress") or {}
        if (p.get("step") or 0) >= 3 or time.time() - t0 > 240:
            break
        time.sleep(1)
    print("  cancelling at", p)
    t1 = time.time()
    code, _ = call("DELETE", "/v1/videos/jobs/" + jid)
    s = wait(jid, "after cancel")
    print(f"  DELETE {code}, cancelled after {round(time.time() - t1)} s")
    after = wait(submit({"prompt": "the red ball keeps rolling", "seed": 11, "continue_from": k["id"]}), "next continuation")

elif PART == "delete":
    k = wait(submit({"prompt": "a red ball rolls across a wooden floor", "seed": 12, "keep_latent": True, "frames": 33}), "kept for delete")
    code, _ = call("DELETE", "/v1/videos/jobs/" + k["id"])
    code2, j = call("POST", "/v1/videos/jobs", {"model": M, "size": SIZE, "fps": 24, "frames": 33, "prompt": "x", "continue_from": k["id"]})
    print(f"  delete {code}; continue it: {code2} {(j.get('error') or {}).get('code')}")

elif PART == "continue":
    src = sys.argv[4]
    _, s = call("GET", "/v1/videos/jobs/" + src)
    print("  source:", s["status"], (s.get("video") or {}).get("kept"))
    c = wait(submit({"prompt": "The man in the bright yellow jacket keeps walking toward the right, static camera. He says: '...let me check over there.'",
                     "seed": 46, "continue_from": src}), "continue after restart")
