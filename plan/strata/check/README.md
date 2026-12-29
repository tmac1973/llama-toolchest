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

## Use a Google Colab L4

Google AI Pro includes 200 Colab compute units a month. Colab has no RTX 40 card, but its L4 (24 GB) is of the same generation (Ada), so it shows whether Strata works on these cards. It does not show the speed of an RTX 4090: the L4 has about 30% of its memory bandwidth, and a limit of 72 W.

Colab has no Docker. `colab.py` unpacks the two images into folders instead and runs the same checks. It needs root and changes the machine, so use it only on a Colab machine, which is deleted at the end.

1. Open <https://colab.research.google.com> once with the account that has the subscription, and accept the terms. **Runtime > View resources** shows the compute units.
2. Install Google's [command-line tool](https://github.com/googlecolab/google-colab-cli), and sign in with the address that it prints:

   ```bash
   uv tool install google-colab-cli
   ```

   ```bash
   colab usage
   ```

3. Start an L4 machine. From here it uses compute units, also when it does nothing.

   ```bash
   colab new -s strata --gpu L4
   ```

   An answer with HTTP 503 means that no L4 is free. On 29 December 2026 there was none for a whole hour. Try again later.

4. Copy the two scripts to it:

   ```bash
   echo '!mkdir -p /content/check /content/strata-check' | colab exec -s strata
   ```

   ```bash
   colab upload -s strata inside.py /content/check/inside.py
   ```

   ```bash
   colab upload -s strata colab.py /content/check/colab.py
   ```

5. Start the test as a process of its own, so that a lost connection does not stop it:

   ```bash
   echo '!nohup python3 -u /content/check/colab.py > /content/strata-check/run.log 2>&1 &' | colab exec -s strata
   ```

   Then keep the machine busy until the test ends, because Colab takes back a machine that does nothing. Repeat this command when the connection is lost. It ends with the test.

   ```bash
   echo '!while pgrep -f check/colab.py >/dev/null; do sleep 20; done; tail -30 /content/strata-check/run.log' | colab exec -s strata --timeout 0
   ```

6. Copy the results, and then delete the machine:

   ```bash
   colab download -s strata /content/strata-check/results.tar.gz strata-l4.tar.gz
   ```

   ```bash
   colab stop -s strata
   ```

The default builds are UD-IQ3_XXS and Balanced. UD-IQ4_XS, the choice for the RTX 4090, needs about 23.3 GiB in llama.cpp with this context, and an L4 has 22.5 GiB. A part of the model would run on the CPU, and the comparison would not be fair.

Two things are different from `run.sh`. The server is not cut off from the internet, because Colab did not allow that when we tried it. What prepare does without a GPU is not tested.

Compare Strata and llama.cpp only when both ran on the same machine. Since 9 December 2026, [some Colab L4 machines are reported to be 2 to 4 times slower than normal](https://github.com/googlecolab/colabtools/issues/6429). `logs/gpu.csv` has the clock and the power of the card during the run.

## Rent an RTX 4090

1. Choose a **virtual machine** with one RTX 4090 (24 GB), 150 GB of disk, driver 580 or newer, and Docker. It needs at least 64 GB of RAM inside. A list can show more than the machine really has: one that was listed with 32 GB had 25 GB.
2. Check it before you start. This must print the name of the card:

   ```bash
   docker run --rm --gpus device=0 ubuntu nvidia-smi -L
   ```

   The answer "could not select device driver" means that the NVIDIA Container Toolkit is missing, as on the machine that we rented from Vast.ai. NVIDIA's package source was there already, so this was enough:

   ```bash
   apt-get update && apt-get install -y nvidia-container-toolkit && systemctl restart docker
   ```

3. Copy this folder to it. Do not copy a key, a token or a private file. The models need no login.
4. Start `./run.sh` in `tmux` or `screen`, so that a lost connection does not stop it.
5. Copy `~/strata-check/result.json` and `~/strata-check/logs` to your own computer.
6. Delete the machine. A machine that is only stopped can still cost money.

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
