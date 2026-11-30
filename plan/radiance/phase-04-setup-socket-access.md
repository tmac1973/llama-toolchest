# Phase 04 — Socket access for container installs (setup.sh)

**Depends on:** 01 (the `docs/guides/radiance.md` page it extends) · **Enables:** Phase 06 and 07 on a container install; Phase 10's field test

## Goal

Give the toolchest container access to the container engine's API socket, on request only. setup.sh asks one question, explains that the access is root-equivalent on a rootful engine, recommends rootless Podman, and adds a compose override (and the matching Quadlet lines) that mounts the socket at `/run/llama-toolchest/engine.sock` and names the container for `Self()`. Without the answer yes, nothing changes.

## Files touched

- `docker-compose.radiance.yml` (new) — the override.
- `setup.sh` — `RADIANCE_SOCKET` variable and `--radiance-socket` / `--no-radiance-socket` flags, the `prompt_radiance_socket` question, `.env` key `LLAMA_TOOLCHEST_RADIANCE_SOCKET=1` plus `LLAMA_TOOLCHEST_ENGINE_SOCKET_HOST=<host path>`, `compose_cmd` adds the file, the Quadlet writer adds the same `Volume=`/`Environment=` lines, help text.
- `scripts/` installer tests (the ones `make installer-test` runs) — cases for the new question and flags.
- `docs/guides/radiance.md` — "Give toolchest access to the container engine" section.
- `docs/manual-install.md` — the override for people who run compose by hand.

## Steps

1. **Override file.** `docker-compose.radiance.yml`:
   ```yaml
   services:
     llama-toolchest:
       volumes:
         - ${LLAMA_TOOLCHEST_ENGINE_SOCKET_HOST}:/run/llama-toolchest/engine.sock
       environment:
         LLAMA_TOOLCHEST_ENGINE_SOCKET: /run/llama-toolchest/engine.sock
         LLAMA_TOOLCHEST_CONTAINER_NAME: llama-toolchest
       security_opt:
         - label=disable
   ```
   `label=disable` applies to the toolchest container only. SELinux otherwise blocks a container from connecting to the engine socket. The file's comment says so, and says the socket gives control over the host.
2. **Which socket.** `detect_engine_socket` uses the runtime `detect_container_runtime` already picked:
   - rootless Podman: `$XDG_RUNTIME_DIR/podman/podman.sock`. If the socket is missing, run `systemctl --user enable --now podman.socket`, which needs no sudo.
   - rootful Podman: `/run/podman/podman.sock`. If it is missing, run `run_sudo systemctl enable --now podman.socket`.
   - Docker: `/var/run/docker.sock`.
3. **Question.** `prompt_radiance_socket` runs only for ROCm installs, after the generation-ports question, and only when `INTERACTIVE` and not `ASSUME_YES` and not set by flag or `.env`. The default is no. The text: "Let llama-toolchest start Radiance containers? This mounts the container engine's socket into llama-toolchest. With rootful Docker or Podman, that gives llama-toolchest full control of this machine (root). With rootless Podman, it controls only your user's containers." When the engine is rootful, add: "Rootless Podman is safer for this." Non-ROCm installs skip the question and print nothing.
4. **Persist.** `write_env_file` writes the two `.env` keys when the answer is yes. `load_env_ports` reads `LLAMA_TOOLCHEST_RADIANCE_SOCKET` back, so `setup.sh up` and `rebuild` keep the choice.
5. **Use.** `compose_cmd` appends `-f docker-compose.radiance.yml` when the choice is on. The Quadlet writer (around `setup.sh:2400`) adds `Volume=<host socket>:/run/llama-toolchest/engine.sock`, `Environment=LLAMA_TOOLCHEST_ENGINE_SOCKET=…`, `Environment=LLAMA_TOOLCHEST_CONTAINER_NAME=llama-toolchest` and `SecurityLabelDisable=true`.
6. **Flags.** `--radiance-socket` and `--no-radiance-socket` set the choice explicitly, as `--gen-ports` does. `RADIANCE_SOCKET=1` in the environment works the same. Both go in the usage text.
7. **Docs.** Explain the question, what it exposes, how to turn it off again (`setup.sh install --no-radiance-socket`), and the manual compose line.

## Build gate

- `bash -n setup.sh`
- `make installer-test`
- `make docs`

## Test plan

- Installer tests: ROCm + rootless Podman + yes → `.env` has both keys with the podman user socket path, and `compose_cmd` includes the override. With no → neither. CUDA → the question is not asked. `--radiance-socket` with `ASSUME_YES` → on without asking. A re-run of `up` keeps the choice from `.env`.
- Manual, on asmodean (rootless Podman, the user's machine, after asking): `setup.sh down`, then `setup.sh up --container --radiance-socket`, then swap the binary in again (asmodean memory). Inside the container, `curl --unix-socket /run/llama-toolchest/engine.sock http://d/_ping` → `OK`.

## Commit

`feat(setup): offer container engine socket access for Radiance (#746)`

## Rollback

Revert the commit, and run `setup.sh install --no-radiance-socket` on machines that answered yes. The override file then stops being used. A leftover `.env` key is ignored by older setup.sh versions.
