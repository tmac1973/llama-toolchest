# External endpoints

An external endpoint is an OpenAI-compatible server that llama-toolchest does not run. You give it a base URL, an optional API key, and the model names that go to it. A request to llama-toolchest that names one of those models goes to that server unchanged. Clients keep one address and one API key, and the endpoint's models show in `/v1/models` next to your other models.

The first use is [Radiance](https://git.radiance.stilldeadco.de/radiance/radiance-ro), an inference server for AMD GPUs. Radiance reads its own `.rad` model files, not GGUF. On an R9700 it runs Inkling 2 Mini about 3 to 8 times faster than llama.cpp. You start the Radiance container yourself, for example with one of the compose files upstream ships, and add it here as an endpoint. [Basalt](#basalt), a server for NVIDIA RTX 50-series cards, works as an endpoint too, and so does any other server that speaks the OpenAI API, on this machine or on another one. To let toolchest start and stop Radiance for you instead, on whole GPUs it reserves, use [Radiance instances](radiance.md).

## Add an endpoint { #add }

1. Start the server and check that it answers, for example `curl http://127.0.0.1:18000/v1/models`.
2. In Settings (`/settings`), open **External endpoints → Add an endpoint**.
3. Give it a **Name**, such as `radiance`. The name shows in the traffic viewer and in the model list (`owned_by: "endpoint:radiance"`).
4. Set the **Base URL** to the server's address without `/v1`, for example `http://127.0.0.1:18000`. If you type `/v1` at the end, toolchest removes it.
5. Set the **API key** if the server needs one. When you edit an endpoint later, leave the field blank to keep the stored key. The stored key goes only to the host it was saved for. If you change the base URL to another host, or from `https://` to `http://`, type the key again.
6. Click **Read models**. Toolchest asks the server for its `/v1/models` list and puts the names in **Model names**. Remove the names you do not want to route. You can also type the names yourself, one per line.
7. Click **Save**.

The card then shows whether the endpoint answers, and the state of each model name there.

## How requests are routed { #routing }

- A POST with a JSON body whose `model` is one of the endpoint's names goes to the endpoint, at the same path. Chat, completions, `/v1/responses`, `/v1/messages`, embeddings, rerank and speech all work this way.
- Toolchest does not add sampling defaults or a system prompt, and it does not load or count anything in the router.
- The client's API key for toolchest is never passed on. The endpoint gets its own key as `Authorization: Bearer …`, or no key.
- If the endpoint does not answer, the client gets HTTP 502 with the reason.
- Requests to every other model name go to the router as before.
- The media routes go there too when their model is one of the endpoint's names:
    - image generation and edits (`/v1/images/generations`, `/v1/images/edits`), JSON or multipart;
    - multipart forms such as audio transcription (`/v1/audio/transcriptions`), sent on byte for byte;
    - OpenAI-style video jobs at `/v1/videos` (see [Video jobs at /v1/videos](../api.md#upstream-videos));
    - realtime sessions at `/v1/realtime` (the WebSocket goes to the endpoint with its key).
- Toolchest's own generation routes (`/v1/images/jobs`, `/v1/images/upscale`, `/v1/videos/jobs`, `/v1/videos/upscale/jobs`, `/v1/music/jobs`, `/v1/sound/jobs`, `/v1/3d/jobs`, `/v1/3d/rig/jobs`) stay with the generation backends.

## Model list and state { #models }

While the endpoint answers, each of its model names is in `/v1/models` with `meta.kind: "text"`, `meta.endpoint` and `meta.state`. They are also in `/api/service/loaded-models`, which Haruspex reads. An endpoint that does not answer is left out, so clients do not offer models that cannot answer. Toolchest asks each endpoint for its list at most every 10 seconds.

| `meta.state` | Meaning |
|---|---|
| `loaded` | The model is ready. A server that has no state of its own always shows this. |
| `loading` | The endpoint is loading the model, or the server is still starting. |
| `unloaded` | The model is not in VRAM: the server unloaded it or parked it in host RAM, or its last load failed. The next request for it loads it again. That takes a few seconds, and the request waits. |

When the endpoint gives a context size (Radiance and vLLM send `max_model_len`, Basalt `context_length`), it is shown as `meta.context_size`, and as the capabilities' `context_size` in loaded-models. Radiance gives it only while the model is loaded. While the model is parked or cold, toolchest shows the size it saw last. The same goes for vision. Toolchest keeps what it saw in `<data>/cache/endpoint-models.json`, so a restart of toolchest does not lose it. A model that has never been loaded shows no context size and no vision until its first load.

An endpoint does not say how many requests it can serve at once, so its models show `parallel: 1` and `context_shared: false`, in `meta` and in the capabilities. A client such as Haruspex then sends one request at a time, which is safe on any server. If you know the server takes more (vLLM, llama-server with `-np`), turn on parallel requests in the client. When the endpoint marks a model as taking images, `meta.capabilities` lists `vision` and the capabilities show `vision: true`.

An endpoint's model is listed as a chat model (`chat` in `meta.capabilities`) unless the endpoint says that it isn't one. Radiance does: its embedding models list `embedding`, and its rerankers `rerank`, in place of `chat`, as the models of a [Radiance instance](radiance.md#routing) do. Most other servers don't say what a model is for.

A Basalt endpoint also says how a model thinks. `meta.reasoning_effort_levels` then lists the `reasoning_effort` values it takes, with `none` (thinking off) first, and the capabilities carry the same `reasoning` block as for a [Radiance instance](radiance.md#api).

## Live Performance { #live-performance }

When the endpoint's chat answers carry llama.cpp's `timings` object, the speeds show on the Server page under Live Performance, under the model name, with the engine `Endpoint · <id>`. This works for `/v1/chat/completions` and `/v1/messages`. Radiance and Basalt send this object. Servers that do not send it are not shown there.

## Names that clash { #names }

A model name can go to only one place. Toolchest refuses to save an endpoint name that is already a downloaded model, the [default model name](settings.md#default-model), a fork instance, a generation instance, a model of a Radiance, Basalt or Strata instance, or a name another endpoint routes. It also refuses a new instance with an endpoint's name. If you download a model with that name later, the endpoint still gets them.

## GPUs and memory { #gpus }

Toolchest does not know which GPUs an external server uses. If the server runs on this machine, the router and the generation backends can still load models onto its GPUs, and those loads can run out of memory. Radiance keeps its GPU memory even after it parks or unloads a model. For now, keep the router's models and the generation instances off the GPUs the server holds. To let toolchest reserve the GPUs, use a [Radiance](radiance.md), [Basalt](basalt.md) or [Strata](strata.md) instance instead of an endpoint.

## Radiance example { #radiance }

This runs Inkling 2 Mini on GPU 0 with rootless Podman, from the folder that holds `radiance.yaml`:

```yaml
server:
  host: "127.0.0.1"
  port: 18000
  api-key-env: RADIANCE_API_KEY
memory:
  gpu-headroom-mib: 160
scheduler:
  load-timeout: 600s
models:
  inkling-2-mini:
    model: /models/inkling-2-mini-iq4r-v4/inkling-2-mini-iq4r-v4.rad
    tp: 1
    max-model-len: 65536
    kv-cache-dtype: i8
    num-speculative-tokens: 7
    draft-window: adaptive
```

```bash
podman run -d --name radiance --init --network host \
  --group-add keep-groups --device /dev/kfd --device /dev/dri \
  --ulimit memlock=-1:-1 --stop-timeout 60 \
  -e ROCR_VISIBLE_DEVICES=0 -e RADIANCE_API_KEY="$(cat key)" \
  -v "$PWD/radiance.yaml:/etc/radiance/radiance.yaml:ro,Z" \
  -v "$HOME/models/rad:/models:ro" \
  docker.io/stilldeadcode/radiance:2.4.1 --config /etc/radiance/radiance.yaml
```

Then add the endpoint with base URL `http://127.0.0.1:18000` and the key from the `key` file.

- If toolchest runs in a container, `127.0.0.1` is the container itself. Use the host's LAN address instead, and set Radiance's `server.host` to that address or to `"::"`.
- With rootless Podman, use `--group-add keep-groups`. The host's numeric `render` and `video` group IDs do not work there.
- On Fedora and other SELinux hosts, SELinux blocks io_uring in the container, even with seccomp off. Radiance then reads some model data more slowly. `--security-opt label=disable` allows io_uring, but turns SELinux off for that container.
- Radiance's `/health` returns 503 while a model it must load is not loaded, and with several models `/ping` is refused because it names no model. To check that the server is up, ask for `/v1/models`.

## Basalt example { #basalt }

Toolchest can also start and stop Basalt for you: see [Basalt](basalt.md). This example is for a server that you run yourself.

[Basalt](https://github.com/jesdga95/basalt) runs `.basalt` model files on NVIDIA Blackwell cards (RTX 50-series and newer workstation cards) with driver 580 or newer. Upstream publishes no container image, so you build one from a release tag. The build takes several minutes:

```bash
git clone --depth 1 --branch v0.11.0 https://github.com/jesdga95/basalt
```

```bash
docker build -t basalt:0.11.0 basalt
```

Make a folder `basalt-data` that user ID 1000 can write to, and put `basalt_config.json` in it:

```json
{
  "version": 2,
  "models": [
    {
      "model": "/models/Qwen4-35B-A3B-NVFP4.basalt",
      "alias": "qwen4-35b-a3b",
      "gpu": 0,
      "kv": "int8",
      "max-context": 131072,
      "vision": "dynamic"
    }
  ],
  "server": { "port": 8080 }
}
```

Put an API key in the file `basalt-secrets/api_key`, which user ID 1000 must be able to read. Then start the server on GPU 0:

```bash
docker run -d --name basalt --device nvidia.com/gpu=0 \
  --read-only --tmpfs /tmp --cap-drop ALL --security-opt no-new-privileges \
  --ulimit memlock=-1:-1 -p 127.0.0.1:8080:8080 \
  -e LD_LIBRARY_PATH=/lib/x86_64-linux-gnu \
  -v "$PWD/basalt-data:/data" -v "$PWD/basalt-secrets:/run/secrets:ro" \
  -v "$HOME/models/basalt:/models:ro" \
  basalt:0.11.0 --api-key-file /run/secrets/api_key
```

Then add the endpoint with base URL `http://127.0.0.1:8080` and the key from the file. **Read models** fills in `qwen4-35b-a3b`, the `alias` from the config.

- Toolchest shows the model's context size, its state, whether it takes images, and its reasoning levels.
- If toolchest runs in a container, `127.0.0.1` is the container itself. Publish the port on the host's LAN address instead (`-p <address>:8080:8080`), and use that address in the base URL.
- `--device nvidia.com/gpu=0` needs a CDI file from the NVIDIA Container Toolkit. `nvidia-ctk cdi list` shows the names it knows.
- Experts that do not fit in VRAM stay in host RAM: about 16 GB for this model on a 16 GB card. What does not fit there either is read from the disk, which is slower.
