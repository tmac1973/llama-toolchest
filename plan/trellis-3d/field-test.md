# Field test — image to 3D with trellis.cpp (issue #1077)

Run on 2026-12-31 with main eba4836a (phases 01–05 merged) and the fixes of
this phase. trellis.cpp was main 6b9d57f, model set TRELLIS.2 4B Q8 unless a
row says F16.

| | asmodean | baphomet |
| --- | --- | --- |
| GPU | 2× Radeon AI PRO R9700, 32 GiB | GeForce RTX 5080, 16 GiB |
| Install | Container install (rootless Podman), ROCm 10; a second, scratch host install for Vulkan (Mesa 26.3.2) | Container install (Docker), CUDA 12.8, driver 595.112.07 |

baphomet is also a CI runner. Its times below come from runs with no CI job
beside them, unless marked with *. A CI job slows the parts that run on the
CPU.

The test pictures: the goblin that Measure uses, a knight (WebP, cut out), and
nine new sprites from Ming-Image 0.2: a treasure chest, a tree, a house, a
ship, a dragon, a sword, a robot, a cart and a potion.

## Results

A dash means that the check did not run on that machine.

| Check | asmodean | baphomet |
| --- | --- | --- |
| 1. Build at `latest` | ROCm 3 min 6 s; Vulkan 2 min (host install; the container has no Vulkan and says so) | CUDA 8 min 32 s* |
| 2. Download | Q8 10.0 GB; F16 then only its eight own files, 80 s | Q8 10.0 GB |
| 3. Measure | See the next table | See the next table |
| 4. Jobs: PNG, JPEG and WebP pictures, 5,000 to 500,000 faces, 1024 to 4096 texture, WebP textures, normal map, box UV | All right; the files have the triangles, texture sizes and formats that were asked for | The same |
| 4. 500,000 faces with a 4096 texture | No more memory than the default at 512 and at 1024 | The same |
| 5. Blender 5.3.1 | PNG and WebP textures and the normal map open | The same |
| 6. Two GPUs at the same time | Each instance returned its own model | – |
| 7. Cancel in the shape stage | GPU free after 0.2 s; the next job ran | GPU free after 0.5 s; the next job ran |
| 8. Queue | A 3D job waited for an image job on the same GPU, then started its stopped instance and ran | – |
| 8. Eviction by an LLM | With both reservations raised by hand to about 30 GiB, a small LLM was asked for while a 3D job ran: it waited for the job, then both 3D instances stopped, their memory came back and the LLM loaded. The next 3D job unloaded the LLM and started its instance again | Not tested: the llama.cpp router was not running there. Basalt, which takes a whole GPU, did not start by itself while the 3D instance held its reservation, and said why |
| 9. Ten jobs in a row | – | 0.8 GiB between jobs, no growth |
| 10. Bad input | Text file, empty file, cut-off PNG: `bad_image`. Over the measured resolution: `over_measured_resolution`. Not measured: 503 | The same |
| 11. Restart during a job | No `trellis-server` left, GPU free, the job says "the server restarted before the job finished" | – |
| 12. Try it dialog | – | A picture became a model in the browser; no request to another host |
| 13. Auto-start | – | The instance started by itself |

## Measure

Peaks are up to the last stage (see the third problem below). The
reservations follow the new rule (see the second).

| | R9700, ROCm | R9700, Vulkan | RTX 5080, CUDA |
| --- | --- | --- | --- |
| Q8 at 512 | 90 s, 2.4 GiB → 5.0 | 121 s, 2.8 GiB → 6.0 | 59 s*, 2.4 GiB → 5.0 |
| Q8 at 1024 | 6 min 51 s, 5.6 GiB → 11.5 | 8 min 16 s, 7.1 GiB → 14.5 | 3 min 31 s, 4.8 GiB → 10.0 |
| Q8 at 1536 | 15 min 46 s, 7.9 GiB → 11.5 | 16 min 54 s, 9.1 GiB → 13.0 | 7 min 16 s, 7.7 GiB → 11.0 |
| F16 at 512 | 92 s, 3.4 GiB → 7.0 | – | – |
| F16 at 1024 | 7 min 3 s, 6.2 GiB → 12.5 | – | – |
| F16 at 1536 | 16 min, 10.4 GiB → 14.5 | – | – |

System RAM at the peak of the Q8 set: 3 GiB at 512, 6.5 GiB at 1024 and
12 GiB at 1536.

The longest silence in the log at 1536 was 64 s on ROCm and 395 s on Vulkan.

## Memory by object

Jobs at resolution 512 on the RTX 5080, use of the whole card. "Voxels" are
the parts of space the surface goes through, and they decide the memory.

| Object | Voxels | Memory | Time |
| --- | --- | --- | --- |
| Sword | 0.1 M | 2.3 GiB | 18 s |
| Tree | 0.3 M | 2.3 GiB | 20 s |
| Dragon | 0.5 M | 2.3 GiB | 23 s |
| Ship | 0.8 M | 2.3 GiB | 30 s |
| Goblin (Measure) | 1.0 M | 2.4 GiB | 34 s |
| Robot | 2.1 M | 3.4 GiB | 58 s |
| House | 2.4 M | 3.6 GiB | 66 s |
| Potion | 3.1 M | 4.2 GiB | 76 s |
| Cart | 3.6 M | 4.3 GiB | 95 s |
| Treasure chest | 4.2 M | 4.5 GiB | 109 s |

At 1024 the chest needed 9.4 GiB and 10 min 7 s* on the RTX 5080, and 10.3 GiB
and 21 min on the R9700. At 1536 it is over trellis.cpp's token limit, so
trellis.cpp makes it with the grid of 1024: 10 min 23 s* and 9.7 GiB on the
RTX 5080, inside the 11.0 GiB that Measure at 1536 reserves. With Vulkan the
chest at 512 needed 5.5 GiB, inside 6.0 GiB.

## Problems found and fixed

1. **A haze of transparency spoiled the model.** Ming-Image leaves some
   pixels a little transparent. One pixel with an alpha below 250 is enough
   for trellis.cpp to take the picture as already cut out, so it built the
   background into the model: the chest became a closed box. Toolchest now
   puts such a picture on white. With that, the Ming sprites give
   the same kind of model as opaque copies of them.
2. **The reservation was too small for solid objects.** They need up to twice
   the memory of the goblin. Measure now reserves twice the peak at 512 and
   1024, and 1.4 times the peak at 1536. With a text model on the rest of the
   card, the chest at 1024 ran inside its reservation on the R9700.
3. **A burst in the last stage could double the measured peak.** On ROCm and
   CUDA the mesh reduction takes 0.1 to 3 seconds and, on the R9700, up to
   13 GiB when the card has that much free (it also ran with 11 GiB free).
   Whether Measure saw it was chance. It does not count the last stage any
   more. Without the memory, trellis.cpp reduces the mesh on the CPU.
4. **The memory of the last model stayed.** On ROCm the server keeps about
   2 GiB after a model at 1024, and the next peak was 7.8 GiB, not 5.8.
   Vulkan does the same with 1 to 2 GiB. CUDA does not. On ROCm and Vulkan,
   toolchest now restarts a server that has made a model before its next one,
   which takes 3 to 5 seconds. On ROCm, three goblins in a row then
   had the same peak. On Vulkan we ran an earlier form of the fix, which
   restarted right after the model: a goblin after the chest needed no more
   than on a fresh server. The restart moved to the next job because a start
   empties the log.
5. **Measure at 1536 failed on Vulkan as "stopped making progress".** The mesh
   reduction there runs mostly on the CPU and is silent for 6.5 minutes. The
   check for a stuck run now leaves out the last stage.
6. **A job that ran out of memory did not say so.** It said "3D reconstruction
   failed" with a log line. It now says that the GPU memory ran out, and what
   to do.

## Notes

- **Flat pictures.** The tree, drawn from the front, became a flat board with
  three seeds out of four, with and without the haze. That is the model, not
  toolchest. The docs give the tip.
- **Vulkan on a machine with several GPUs.** Toolchest passes its own GPU
  number to Vulkan. On asmodean an Intel Arc A310 is Vulkan's device 0, so the
  first test ran on it. All Vulkan generation backends share this. Also,
  trellis.cpp's own Vulkan steps (`deform_vk`, `decimate_vk`) pick a GPU by
  themselves. For the test, Mesa's `DRI_PRIME=pci-…!` showed one GPU only,
  which solved both. Fixed since then, see
  [Vulkan and several GPUs](../../docs/guides/builds.md#vulkan-gpus).
