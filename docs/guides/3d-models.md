# 3D models

Give toolchest one picture of an object and it makes a textured 3D model of it: a GLB file you can turn around in the browser, open in Blender, or load into a game engine. The model comes from Microsoft's TRELLIS.2-4B, which runs on [trellis.cpp](https://github.com/pwilkin/trellis.cpp), a separate engine that shares the GPU with your other models the same way image and music models do.

![A cartoon goblin with a helmet and a mace, on a white background](../assets/3d-models/goblin.png){ width="240" }

![The 3D model made from that picture, seen from the front, the side and the back](../assets/3d-models/goblin-model.png)

The one picture is all that TRELLIS.2 had to work with; it made up the side and the back by itself. We made this model at resolution 1024 with the Q8 set and a limit of 25,000 triangles. (The goblin is the test picture of trellis.cpp, © 2026 Piotr Wilkin, MIT License.)

## The two sets { #sets }

The catalog has two sets, tagged *image* and *GLB*. They hold the same models at two sizes, and they share two of their ten files, so having both takes less disk space than the two downloads added together.

| Set | Download | Peak VRAM at resolution 1024 | What Measure reserves for it |
| --- | --- | --- | --- |
| **TRELLIS.2 4B Q8** | 10.0 GB | 5.6 GiB (R9700), 4.8 GiB (RTX 5080) | 11.5 GiB (R9700), 10.0 GiB (RTX 5080) |
| **TRELLIS.2 4B F16** | 16.5 GB | 6.2 GiB (R9700) | 12.5 GiB (R9700) |

Start with **Q8**. In our tests it was as fast as F16, and it needs less disk space and a little less memory.

The peaks are for the goblin above. It took about 7 minutes on a Radeon AI PRO R9700 and 3.5 minutes on a GeForce RTX 5080.

The object makes a large difference, because the engine only works on the parts of space that the surface goes through. Here is what a few pictures needed with the Q8 set at resolution 512 on the RTX 5080:

| Object | Time | VRAM |
| --- | --- | --- |
| Sword | 18 s | 2.3 GiB |
| Ship | 30 s | 2.3 GiB |
| Goblin | 34 s | 2.4 GiB |
| Robot | 58 s | 3.4 GiB |
| Cart full of food | 95 s | 4.3 GiB |
| Open treasure chest | 109 s | 4.5 GiB |

At 1024 the chest took 10 minutes and 9.4 GiB on the RTX 5080, and 21 minutes and 10.3 GiB on the R9700. That is why a reservation is so much larger than the goblin's peak.

## Set it up { #setup }

1. **Turn on generation backends** in Settings (`/settings`), if they are not on already.
2. **Build trellis.cpp** on Builds (`/builds`): pick the *trellis.cpp* project and keep the ref at `latest`. [trellis.cpp](builds.md#trellis) says what a build needs.
3. **Download a set** on Download Models (`/models/browse#generation`), on the *Model sets* tab.
4. **Add an instance** on Models (`/models`), on the *Generation* tab: press *New instance* and choose the build and the GPU. It then shows on the Server page.
5. **Measure it.** An instance can only start once it has a VRAM reservation, so the first *Start* measures for you.

### Measure and the resolution limit { #measure }

*Measure* asks for a resolution: 512, 1024 or 1536. A higher one gives a more detailed model and needs more time and memory. Toolchest then makes one model from a test picture, a character with many small parts, with nothing else on the GPU. It reserves twice the peak at 512 and 1024, and 1.4 times the peak at 1536, because solid objects need more memory than that character (see [the table above](#sets)). On a small card it reserves what the card can give. The row shows the result as *measured for up to 1024*, for example. That is the highest resolution the instance takes; to allow more, measure again at a higher one. An instance whose reservation you typed in by hand takes 512 only.

| Resolution | R9700, ROCm, Q8 | R9700, ROCm, F16 | RTX 5080, CUDA, Q8 |
| --- | --- | --- | --- |
| 512 | 1.5 minutes, reserves 5.0 GiB | 1.5 minutes, reserves 7.0 GiB | 1 minute, reserves 5.0 GiB |
| 1024 | 7 minutes, reserves 11.5 GiB | 7 minutes, reserves 12.5 GiB | 3.5 minutes, reserves 10.0 GiB |
| 1536 | 16 minutes, reserves 11.5 GiB | 16 minutes, reserves 14.5 GiB | 7.5 minutes, reserves 11.0 GiB |

A Vulkan build works too, but it was slower on the R9700 and needed more memory: at 1024 it took about 8 minutes and reserves 14.5 GiB.

At 1536, trellis.cpp makes a very solid object with the detail of 1024, because it has an upper limit there. That is why 1536 needs hardly more memory than 1024.

`trellis-server` has no setting that limits its memory. Toolchest watches the test instead, and stops it when it needs more than the card can give the instance.

Each instance keeps its temporary files in a folder of its own, `gen-instances/<instance>/tmp` in the data folder, which toolchest empties at each start. Deleting the instance deletes that folder too.

## Try it { #try-it }

A measured 3D instance has a **Try it** button on the Server page. Choose a picture, or drop one on the dialog, and press **Make 3D model**. A stopped instance starts on its own. The dialog says what the engine is doing, from *Finding the rough shape* to *Reducing and packing the model*.

The finished model appears in the dialog. Drag to turn it, scroll or pinch to zoom, and press **Download GLB** to save it. The file is named after the picture and the seed, such as `goblin-s42.glb`.

Next to the download is **Rig it**, which gives a character a skeleton so that it can be animated. It needs a [rigging instance](rigging.md#setup) on the same toolchest, and is off until there is one.

You can leave everything but the picture as it is. These are the settings you are most likely to change:

- **Resolution** starts at 1024, or at the instance's limit when that is lower. The ones above the limit are off until you [measure](#measure) at them.
- **Faces** is the most triangles the model may have.
- **Seed** picks one of many possible models. When the first one has an odd back, try another seed.

*More options* has the texture's size and format, a normal map, how the background is taken out, and the UV layout.

Closing the dialog does not stop the job; open it again to see where it is. **Cancel job** does stop it. `trellis-server` cannot stop a model once it has begun, so toolchest restarts it, and the next job starts as soon as it answers again.

## Pictures that work { #pictures }

- **One object, all of it in view.** What is cut off at the edge is cut off in the model.
- **A plain or a transparent background.** A picture that is already cut out keeps its transparency. For any other picture, the BiRefNet model takes the background out. Some image models, Ming-Image among them, leave a faint haze of transparency over the whole picture. Toolchest ignores that haze and puts the picture on white, because trellis.cpp would otherwise build the background into the model.
- **No painted shadow.** A shadow under the object becomes a thin plate under the model.
- **An object seen from an angle.** A flat drawing seen straight from the front can come out as a flat board with the picture on it. Our picture of a tree did, with three seeds out of four. Try another seed first, then a picture that shows a side of the object as well.
- **Save it upright.** Phone pictures often carry a mark that says how to turn them, and trellis.cpp does not read it, so the model can come out lying on its side.
- **PNG, JPEG or WebP**, up to 32 MiB. Toolchest checks the picture before the job joins the queue, so a damaged file gets a clear error at once instead of a failure some minutes later.

There is no prompt. To start from text, make the picture with an [image model](generation.md) first, and ask it for a single object on a plain white background.

## Models for games { #games }

A model gets up to 300,000 triangles unless you say otherwise (150,000 at resolution 512). That is far too many for most games.

- **Set a face limit.** 5,000 to 25,000 suits most props. The engine makes the full model first and then reduces it, so a low limit does not save time.
- **Turn on the normal map** for models with few faces. It is an extra texture with the small bumps of the surface, and it brings back some of the detail that the reduction took away.
- **Pick the texture size.** The default is 2048 pixels, or 1024 at resolution 512. Small props look fine at 512 or 1024, and the file gets much smaller.
- **Keep PNG textures unless you know your tools.** WebP makes a smaller file, but it opens only in programs that know the glTF extension `EXT_texture_webp`.

## The API { #api }

Clients use [`/v1/3d/jobs`](../api.md#generation-api). A job takes one picture and gives back one GLB file. Name the instance or the set as `model`, or leave it out when there is only one 3D instance.

```bash
curl $BASE/v1/3d/jobs -F image=@goblin.png -F faces=25000 -F seed=42
# {"id": "3f9c…", "status": "running", "phase": "preparing", "queue_position": 0}
curl $BASE/v1/3d/jobs/3f9c…
curl -o goblin.glb $BASE/v1/3d/jobs/3f9c…/model
```

The [API page](../api.md#generation-api) has every field. In `/v1/models`, each 3D instance gives its highest resolution as `meta.max_resolution`.

A character can get a skeleton, so that it can be animated: send the ID of the finished job to [`/v1/3d/rig/jobs`](../api.md#rig-jobs). [Rigging 3D models](rigging.md) shows both steps.

## Limits { #limits }

- **A job can still run out of memory.** The reservation has room for the solid objects we tried, but the memory a model takes depends on the picture, and there is no upper limit at 1024. The job then fails and says that the GPU memory ran out. Use a smaller resolution, or free memory on that GPU.
- **The last step can be slow.** trellis.cpp reduces the finished mesh on the GPU in a few seconds. For a large mesh that can take several GiB for a moment. When the GPU does not have them, trellis.cpp does the same work on the CPU, which takes longer. Vulkan builds are always slow here.
- **The server restarts between models on ROCm and Vulkan.** There it keeps some GPU memory after each model, and the next one would need more than Measure saw. So toolchest restarts it when the next job begins, which takes a few seconds. CUDA builds do not need it.
- **A detailed shape can get a softer texture.** At 1536, and for very solid objects at 1024, the engine paints with its smaller texture model. The shape stays as detailed and the texture image as large, but the texture itself shows less.
- **Not every GPU is tested.** We have run it on a Radeon AI PRO R9700 with ROCm and Vulkan, and on a GeForce RTX 5080 with CUDA. Nobody has tried a Metal build with toolchest.

## Licenses { #license }

TRELLIS.2 and the BiRefNet background model are under the MIT License. The image encoder, DINOv3, is not: it has Meta's [DINOv3 License](https://ai.meta.com/resources/models-and-libraries/dinov3-license). That license does not allow military or warfare purposes, nuclear applications, espionage, or work on guns and illegal weapons, and it asks you to name DINOv3 in research you publish with it. Read it before you use the models in a product.
