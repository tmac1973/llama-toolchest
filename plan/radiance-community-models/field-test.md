# Community models field test (#1110, Phase 07)

Run on 2027-01-01 on two machines.

- **asmodean**: Fedora, two Radeon AI PRO R9700 (32 GB each, power cap 210 W), rootless Podman, a container install with the engine socket. It ran all steps.
- **baphomet**: Ubuntu, Docker 29.10.2, no AMD GPU. It ran steps 11 and 12 with a second toolchest beside the installed release, as a process on the host. Radiance needs an AMD GPU, so this binary reported two R9700 cards that are not there.

toolchest was `main` at 1876e7e5 (after Phase 06), copied into the container of release 2.82.0. The fixes of this phase were checked there at the end, with a build of this branch. Radiance was `stilldeadcode/radiance:2.14.0` where nothing else is named.

## Results

| Step | What | Result |
| --- | --- | --- |
| 1 | The new build takes over a running Radiance container | Pass. Same container ID and start time. `radiance.json` and the config files of all three instances kept their hashes, and the model went on answering. |
| 2 | Upgrade of a GLM-5.3-Flash instance from the old list | Pass. 2.82.0 and the new code wrote identical config files for it and for the three real instances. The Instance YAML shows the kernel order and the timeout, and a `load-timeout: 3600s` set by hand stayed. |
| 3 | The Radiance models card | Pass. 58 repos of StillDeadcode, as on the Hub with the `radiance` tag. **All publishers** shows 500. A click on a name filters. It fits on a phone (375 px). |
| 4 | Files of StillDeadcode repos from before 2026-11-14 | Pass. Six repos, no format note. |
| 5 | Download a small StillDeadcode model, **Use these**, start, chat | Pass with `minicpm5-2b-iq8r`. The older `minicpm5-2b-fp8` does not load; see finding 2. |
| 6 | **Use these** beside a `load-timeout` of one's own | Pass. It added the kernel order, kept 3600s and named both values. Radiance's log lists `glm`, `libr4d`, `libavx` and `libref` from `server.kernels`. See the note below. |
| 7 | Which changes need a restart | Pass. Radiance's check took `gpu-memory-mib: 20000`. A new kernel order asked for a restart. A new GPU headroom was reloaded, with the same start time. |
| 8 | Cards with TP 4 on a machine with two GPUs | Pass. "By its file size the model fits on 2" for 45 GiB, and "needs about 6" for 150 GiB. |
| 9 | Files of repos whose cards name an image | Pass. A public, a local and a private image each show their own line before a download. |
| 10 | A publisher's image, from the card to a chat | Pass. `Aijuus/Relic-Y2K-20B-Chat-rad` with `juupp/radiance:2.10.1-relic`: **Use this image**, **Use these**, save (10 s with the pull), start (76 s), and it answers on both GPUs. |
| 11 | A new build under the same tag, **Update**, **Roll back** | Pass. Two instances ran the first build. The rows showed the new one 624 s after the push, because an answer from a registry is kept for 10 minutes. **Update** moved one instance, which restarted and answered on the new build. **Roll back** took it back to the first build, and it answered again. The other instance kept running the first build all the time. |
| 12 | The registries out of reach | Pass. With every packet to the registries dropped and toolchest just started, the Server page took 0.05 s and the table 0.01 s, the same as with the registries in reach. Stop, start and a chat worked. The instance dialog took 3.4 s the first time, because it waits up to 4 s for the list of Radiance releases. |
| 13 | Radiance Convert | Pass. 17 models from the recipes of 2.14.0. The plan for `Qwen/Qwen3.5-9B` recommends `matilda-quokka-1-40b-iq8r.recipe`. |

For step 6, no small model has a card with both settings. The real card of GLM-5.3-Flash was used with a small model's file under its name, and the model's own settings were replaced before the start. Step 8 used files that are large only on paper, under the names of two real repos.

## Steps 11 and 12 with Docker

A registry on the machine held two builds under the tag `latest`. Two instances were on the first build when the second one came.

- Both rows showed "new build of latest". **Update** moved only the instance it was pressed for, and the other one kept its offer.
- **Roll back** went to the first build, and a second time back to the new one.
- An edit of the context kept the build.
- With the registry off and the old build removed from the disk, **Roll back** was refused with HTTP 502 and the reason. The instance stayed as it was.
- With the registry off, the table took about 1 ms.
- A start got as far as the missing `/dev/kfd`.

## Findings

1. **radiance-ktq r0.8.0 hid every build of radiance-ktq.** It came out on the day of the test, with a manifest that lists several plugins. toolchest found no archive in it, and the dialog said that the list of builds could not be read. Release 2.82.0 has the same fault. Fixed here: toolchest reads both layouts, and a manifest that it cannot use no longer hides the other builds. With the fix, asmodean listed r0.8.0, downloaded and unpacked it (167 MB) in 13 s, and an instance with that set started and answered.
2. **An old file of StillDeadcode does not run on Radiance 2.14.0.** `minicpm5-2b-fp8` was converted on 2026-10-01. It was the only file of that age in the test. Its card sets `kv-cache-dtype: fp8`, which Radiance refuses for it, and it does not load with the other cache types either ("rad_arch_declare returned unsupported"). The state shows Radiance's reason. Nothing to change in toolchest; the search shows the newest models first.
3. **"tp must be from 1 to 1, the number of GPUs"** was the answer to a card's TP 2 with one GPU chosen. Fixed here: "TP 2 needs 2 GPUs, but the instance has 1. Choose more GPUs or a smaller TP".
4. **Docker 29 keeps old builds too.** The docs said that `docker image prune` removes a build that has only a digest. A labelled test image showed that it does not. Fixed here.
5. **"context deadline exceeded"** was the reason in the refusal of **Update** when a registry was silent, after the whole address of the request. Fixed here: "… did not answer in time", and the address is gone from the other reasons too.
6. **Models in parts.** Several community repos split a model into `.rad.part-00`, `.rad.part-01` and so on. toolchest said that such a repo has no `.rad` files. Not changed here; #1127 added the download of such models on the same day.

## Not tested

- A running model with Docker, because baphomet has no AMD GPU.
- A real phone. The pages were checked in a browser at 375 px.

## Afterwards

The test instances, models, images, the plugin set r0.8.0 and the registries were removed from both machines. asmodean runs the build it had before, with its `radiance.json` from before the test.

## With release 2.83.0

Run on asmodean later the same day, after `./setup.sh quick` had moved it from a build of `main` to 2.83.0. Both tests passed.

**A model in parts (#1127).** `dad-vibes/Qwen3.8-Flash-Next-GSQ-RCO-Coder-IQ1_M-MTP-rad` has 6 parts and 57.2 GiB.

- During the third part, toolchest was stopped and one byte of the second part was changed on the disk.
- After the start the download went on by itself. toolchest read the file again, logged that part 2 is not the repository's, and continued from there.
- The joined file had the SHA-256 that the publisher gives for it. The download took 8 min 36 s, including the stop and the part that came twice.
- The unfinished file was not offered as a model. The check for updates found no change.
- The model was not started. It needs plugins that the stock image does not have. Before the download, toolchest answered that the stock image does not load it.

**A KTQ model with radiance-ktq r0.8.0.** The model was `nemochonk-nano-95b-a7b-preview-uncensored-ktq-v1-m357.rad` on both GPUs at 1,048,576 tokens, with the publisher's settings from **Use these**.

- It loaded in 28 s. A sum, a tool call and a picture were answered correctly.
- The work buffers take 1.16 GiB per card with `max-num-batched-tokens: 4096`. With r0.7.20 they took 5.54 GiB, and the model did not fit without a smaller value.

asmodean stays on 2.83.0. The model in parts, the plugin set r0.8.0 and the test instance were deleted.
