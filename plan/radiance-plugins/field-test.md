# Plugin sets field test (#1076, Phase 07)

Run on 2026-12-31. Checks 1 to 14 ran on asmodean: Fedora, two Radeon AI PRO R9700 (32 GB each, power cap 210 W), rootless Podman, a container install with the engine socket.

- toolchest: `main` at 979f2f7b (after Phase 06), copied into the container of release 2.80.0.
- Radiance: `stilldeadcode/radiance` 2.14.0 and 2.13.0.
- radiance-ktq: r0.7.19 and r0.7.20 for 2.14.0, r0.7.14 for 2.13.0. r0.7.20 came out on the day of the test.
- Model: `nemochonk-nano-95b-a7b-preview-uncensored-ktq-v1-m357.rad` (51.5 GB), on both GPUs (`tp: 2`) at 1,048,576 tokens, with the settings from its card.

Check 15 ran on a workstation: Arch-based Linux, one Radeon RX 9070 XT (16 GB, also used by the desktop), rootless Podman, a user install on the host. It had toolchest `main` at 979f2f7b with this phase's fix, Radiance 2.14.0 and radiance-ktq r0.7.20.

"Answers" below means three requests through toolchest's API: a sum in a chat, a call of a weather tool, and a description of a picture with a red square. All three were right each time.

## Results

| Check | What | Result |
| --- | --- | --- |
| 1 | The new build takes over the running Radiance container | Pass. Same container ID and start time. |
| 2 | Save the existing instances without a change | Pass, through the API for both and in the dialog for one. `radiance.json` stayed the same to the byte. |
| 3 | Labels in the search and the file lists | Pass. Of 31 results, the three KTQ repos have the label. All four files of the test model's repo show `mistrallarge5`, `ktq` and radiance-ktq. |
| 4 | Save the KTQ model without a set | Pass: refused. "No plugin of stilldeadcode/radiance:2.14.0 can load nemochonk-nano-95b-uncensored: it needs one for mistrallarge5 at ktq. …" |
| 5 | A set with a hand-made folder name | Pass. It starts and answers. With the folder renamed, the start is refused: "The plugin set my-ktq is not in /data/models/rad-plugins. …" |
| 6 | Delete the set, download it again, cut the network at 15% | Pass. See below. |
| 7 | 2.13.0 with the set for 2.14.0, with and without `plugin-options` | Pass: both refused, "was built against ABI version 54; this engine is version 53". The running instance kept answering. |
| 8 | Move to 2.13.0 with r0.7.14 in one save | Pass. One restart, and it answers. |
| 9 | **Update**, **Roll back**, and **Roll back** again | Pass, after a smaller batch for r0.7.20. Findings 1 to 3. |
| 10 | Plugin update within one release, r0.7.19 to r0.7.20 | Pass. Pressed while the instance was still loading its model; it started again with r0.7.20 and answers. |
| 11 | Delete the sets | Pass. The one in use and the one Roll back needs are refused (409), the free one is deleted. |
| 12 | A start that fails, stored without a check | Pass. Failed after 1 s, and the state begins with "no architecture plugin claims 'mistrallarge5' at quantisation 'ktq'". No container was left after the delete. |
| 13 | `git.stilldeadco.de` blocked in toolchest's container, list of builds not yet read | Pass. The dialog opened in 0.1 s, said "The list of radiance-ktq's builds could not be read", and saved. The instance started, answered and stopped. |
| 14 | Restart toolchest while the KTQ instance runs | Pass. Same container, and it answers. |
| 15 | The same flow on a host install with one 16 GB card | Pass. See below. |

### The download

The network was cut with a firewall rule inside toolchest's container. First the packets were only dropped, and the download stayed at 15% for the minute that I waited, with no error. When the connection was then refused, the state became `failed` with "connection reset by peer". The dialog's button is called **Retry** in that state. It went on from the part on the disk, took 9 s for the rest and 3 s to unpack, and the set was selected at the end.

A complete build (151 to 162 MB) took 8 to 9 s to download and 3 s to unpack.

### Update and roll back

With the build not on the disk yet, the update took 11 s for the download and the unpacking, during which the old version kept running, and about 2 s more until the new container ran. Loading the model took between 18 and 86 s, depending on how fast the disk was. Radiance's log gives 0.8 GB/s for a slow one.

### The host install

The model was `nemotron-3.5-embed-8b-ktq-v1-m488.rad` (6.5 GB, `tp: 1`, 32K context from its card).

- The set came from the dialog in 14 s, with unpacking, and was selected at the end.
- Without the set the save was refused: "it needs one for mistral3 at ktq". This save also pulled the image, in 14 s.
- With the set the instance started, and `RADIANCE_HOME` had the folder's path on the host. The models folder is read-only in the container.
- `/v1/embeddings` gave vectors of 4,096 numbers. Two sentences about a cat on a couch had a similarity of 0.50, and one of them with a sentence about interest rates 0.11.
- The set could not be deleted while the instance used it. After the instance was deleted, the set and the model could be.

## Findings

1. **r0.7.20 needs more VRAM than r0.7.19 for this model.** Its work buffers ("activation arena") take 5.54 GiB per card with the card's `max-num-batched-tokens: 4096`, against 1.12 GiB with r0.7.14 on 2.13.0; r0.7.19 left the same room for weights and cache as r0.7.14. The instance failed after the update. 2048 was still about 0.3 GiB too much, and 1024 works. This is a matter of the plugins, not of toolchest. The save check cannot see it, because Radiance's config check loads no model. The docs now say so.
2. **The failure did not say what was too large.** The state only had "out of memory (the reason is said above the startup report)". Radiance writes the reason under "DID NOT FIT", far above the last lines that toolchest keeps. Fixed: those lines now come first, here "all_vram needs 21.78 GiB of weights against a weights pool of 19.23 GiB: 2.55 GiB short". Tested with the log of that start, and on the workstation with a `gpu-headroom-mib` that left too little room: the state began with "all_vram needs 5.01 GiB of weights against a weights pool of 3.16 GiB: 1.86 GiB short".
3. **Roll back of a failed instance does not start it.** It brings back the image and the set, and the row still shows `failed` with the old error until **Start** is pressed. After that it answers. The docs now say that Start is needed.
4. **`/v1/models` calls a Radiance embedding model a chat model.** Radiance's own list says `"chat": false, "embedding": true`, but toolchest writes `"capabilities": ["chat", "vision"]` for it. This has nothing to do with plugins and is not fixed here.

## Left as it was

On asmodean, after the test, `radiance.json`, `llama-toolchest.yaml` and `generation.json` had the same checksums as before, and the instance that ran before runs again and answers. On the workstation, the old version and its settings are back, and the test instance, set, model and image are deleted.

Not tested: RDNA3 cards, which radiance-ktq does not support, and Docker, for which there is no AMD machine.
