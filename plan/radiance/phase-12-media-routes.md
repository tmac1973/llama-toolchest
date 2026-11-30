# Phase 12 — Media routes

**Depends on:** 07 (`routeTarget`, `serveUpstream`) · **Enables:** Phase 13's media test

## Goal

Send the routes that do not pass through the JSON proxy branch to Radiance instances and to external endpoints, when the request names one of their models. These are image generation and edits, multipart forms (audio transcription, image edits), OpenAI-style `/v1/videos` jobs and the `/v1/realtime` WebSocket. Both kinds share one upstream abstraction, so external endpoints gain these routes too.

## Files touched

- `internal/api/gen_images.go` — `handleGenImages` checks `routeTarget` first.
- `internal/api/proxy.go` — the multipart branch checks `routeTarget(multipartModel(r))`.
- `internal/api/upstream_videos.go` (new) — `POST /v1/videos`, `GET /v1/videos/{id}`, `GET /v1/videos/{id}/content`, `DELETE /v1/videos/{id}`, and the job ID → upstream map.
- `internal/api/server.go` — the new `/v1/videos` routes, registered beside the existing `/v1/videos/jobs…` routes; chi's static segments (`jobs`, `generations`, `upscale`) keep winning over `{id}`.
- `internal/api/realtime.go` — `realtimeHandler` checks `routeTarget(model)` and proxies the WebSocket to the upstream.
- `internal/api/endpoints.go` — `serveUpstream` gets a variant that streams the body untouched (multipart), and the upgrade-safe proxy settings.
- `internal/api/*_test.go` — tests below.
- `docs/guides/radiance.md`, `docs/guides/endpoints.md` — remove "not routed yet" for these routes; `docs/api.md` — `/v1/videos`.

## Steps

1. **Images.** At the top of `handleGenImages`, read the model: from the JSON body, or from the multipart form with `multipartModel`, which puts the bytes it read back. If `routeTarget(model)` finds an upstream, call `serveUpstream` with the body unchanged and return. Otherwise the generation path runs as today.
2. **Multipart in the proxy.** In `newProxyHandler`'s `isMultipartForm` branch, after `multipartModel`, check `routeTarget(model)` before `loadForProxy`. On a hit, stream the request (the restored body) to the upstream. This covers `/v1/audio/transcriptions` and any other multipart POST.
3. **Videos.**
   - `POST /v1/videos`: read the JSON or multipart model. With no upstream for it, answer 404 `model_not_found` ("Video jobs at /v1/videos go to Radiance models; for generation instances use /v1/videos/jobs.").
   - On a hit, forward the request. From a 2xx answer, read the `id` field, store `id → upstream ID` in a map (kept in memory; at most 1,000 entries, oldest dropped, entries expire after 24 h), and return the answer unchanged.
   - `GET /v1/videos/{id}`, `GET /v1/videos/{id}/content` and `DELETE /v1/videos/{id}` look up the map and forward. An unknown ID gives 404. The answer says that IDs are forgotten when toolchest restarts.
4. **Realtime.** In `realtimeHandler`, after the subprotocol key is removed: if `routeTarget(query model)` finds an upstream, proxy the upgrade to `ws://<upstream>/v1/realtime?<same query>` with the upstream's key in `Authorization`. `httputil.ReverseProxy` handles `Upgrade` when the response is `101`. Keep `acceptRealtimeProtocol` as `ModifyResponse`. Skip `loadForProxy` for upstreams.
5. **Not-running Radiance instance.** Every route above gives the same 503 answers as the chat path (Phase 07 step 5) when the owner instance is not running.
6. **Traffic viewer.** Multipart and video requests show as `requestNote` with the upstream target, as the router's multipart requests do.

## Build gate

- `go build ./... && go vet ./... && go test ./internal/api/`
- `make js-test`
- `make docs`

## Test plan

- A fake upstream (the `fakeEndpoint` pattern):
  - an image generation with its model name → reaches the fake with its key, and a generation instance gets nothing;
  - a multipart transcription → reaches the fake with the file bytes intact (compare a hash);
  - `POST /v1/videos` → the ID is mapped; `GET /v1/videos/{id}` and `/content` → forwarded; an unknown ID → 404;
  - `/v1/videos/jobs` still goes to the generation handler;
  - a realtime upgrade → the fake sees the upgrade with the upstream key, and messages pass both ways (gorilla-free test with `net/http` hijack, as the existing realtime tests do).
- A stopped Radiance instance → 503 on each route.

## Commit

`feat(api): route image, multipart, video and realtime requests to Radiance and endpoints (#746)`

## Rollback

Revert the commit. Chat and other JSON routes keep working through Phase 07. The media routes go back to the generation backends and the router only.
