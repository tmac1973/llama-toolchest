# Check Strata's image on one machine

`run.sh` tests the official Strata image without llama-toolchest. It downloads the model files, prepares the model, starts the server without internet access, checks the answers, and measures the speed of Strata and of llama.cpp with the same file.

## What you need

- Docker or Podman, and Bash.
- NVIDIA: driver 580 or newer and the NVIDIA Container Toolkit. Podman also needs a CDI file.
- Disk: about 75 GB for two builds on a 16 GB card, and about 110 GB on a 24 GB card, with the images.
- One free GPU. Stop every other program that uses it, because the speed and the memory checks need the whole card.

## Run it

```bash
./run.sh
```

On an NVIDIA card, this uses the image `0.2.44-cuda13` and two builds that fit the card: an Unsloth GGUF, for the comparison with llama.cpp, and one of Strata's own builds. `./run.sh --help` lists the options. Some examples:

```bash
./run.sh --gpu 2 --have /data/models
```

```bash
./run.sh --image 0.2.44-rocm-gfx120x --gpu 1 --build ud-q4_k_xl
```

On an R9700, Strata 0.2.44 can crash with prompts near 100K tokens. This setting is the workaround of the upstream report, and we have not tested it yet (see `../field-test.md`):

```bash
./run.sh --image 0.2.44-rocm-gfx120x --build compact --env STRATA_R9700_Q4_PF_SEL_H16=0
```

- Files and results are in `~/strata-check`, or in the folder of `--dir`. A second run downloads nothing.
- `--have` names a folder with models that you already have. A file there is used only when its name, its size and its SHA-256 are the same. The folder is mounted read-only.
- The script removes its containers and its network at the end, and also at the next start when it was stopped in the middle. It leaves the images and the files.

## Read the results

Each check is one line with `PASS` or `FAIL`. The end shows a table of the speeds, and whether the three numbers of the plan are good enough: prose, code, and reading the prompt of 38K tokens. `result.json` has all results. `logs/` has the full output of Strata and llama.cpp. Neither has a key, because each start makes a new one that is not printed.

## Rent an RTX 4090

1. Choose a **virtual machine** with one RTX 4090 (24 GB), at least 64 GB of RAM, 150 GB of disk, driver 580 or newer, and Docker.
2. Copy this folder to it. Do not copy a key, a token or a private file. The models need no login.
3. Start `./run.sh` in `tmux` or `screen`, so that a lost connection does not stop it.
4. Copy `~/strata-check/result.json` and `~/strata-check/logs` to your own computer.
5. Delete the machine. A machine that is only stopped can still cost money.

### When only containers are for rent

`run.sh` does not work there, because it starts containers itself.

1. Make a container from `ghcr.io/niko1221/strata:0.2.44-cuda13`. Replace its start command with `sleep infinity`: the image's own command downloads engines and models by itself.
2. Copy `inside.py` to it, and run these steps for each build:

   ```bash
   /opt/strata/terminal/python/bin/python3 -I inside.py files --work /workspace --build ud-iq4_xs
   ```

   ```bash
   /opt/strata/terminal/python/bin/python3 -I inside.py strata --work /workspace --build ud-iq4_xs
   ```

3. For the comparison, make a second container on the same kind of machine from `ghcr.io/ggml-org/llama.cpp:server-cuda13`, also with `sleep infinity`. Install `python3` in it, run the step `files`, and start `/app/llama-server` with the options that `run.sh` uses. Then measure it:

   ```bash
   python3 -I inside.py speed --work /workspace --build ud-iq4_xs --url http://127.0.0.1:8080 --label llama.cpp-q8_0
   ```

This way does not check that the server has no internet access. `run.sh` checks that on the other machines.
