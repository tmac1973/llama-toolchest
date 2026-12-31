# 3D models

Give toolchest one picture of an object and it makes a textured 3D model of it: a GLB file you can turn around in the browser, open in Blender, or load into a game engine. The model comes from Microsoft's TRELLIS.2-4B, which runs on [trellis.cpp](https://github.com/pwilkin/trellis.cpp), a separate engine that shares the GPU with your other models the same way image and music models do.

![A cartoon goblin with a helmet and a mace, on a white background](../assets/3d-models/goblin.png){ width="240" }

![The 3D model made from that picture, seen from the front, the side and the back](../assets/3d-models/goblin-model.png)

The one picture is all that TRELLIS.2 had to work with; it made up the side and the back by itself. We made this model at resolution 1024 with the Q8 set and a limit of 25,000 triangles. (The goblin is the test picture of trellis.cpp, © 2026 Piotr Wilkin, MIT License.)

## The two sets { #sets }

The catalog has two sets, tagged *image* and *GLB*. They hold the same models at two sizes, and they share two of their ten files, so having both takes less disk space than the two downloads added together.

| Set | Download | Peak VRAM at resolution 1024 |
| --- | --- | --- |
| **TRELLIS.2 4B Q8** | 10.0 GB | 5.6 GiB |
| **TRELLIS.2 4B F16** | 16.5 GB | about 6.4 GiB |

Start with **Q8**. In our tests it was as fast as F16, and it needs less disk space and a little less memory.

We measured the peaks with the goblin above on a Radeon AI PRO R9700, and each set took a little over 6 minutes for it. A simpler character took less than 2.5 minutes with the F16 set. The object makes such a difference because the engine only works on the parts of space that the surface goes through, and a goblin with a mace, straps and armor plates has a lot of surface. The Q8 figures on this page come from *Measure*. The F16 ones are the use of the whole card in a test outside toolchest, so they can be a little high.

## Set it up { #setup }

1. **Turn on generation backends** in Settings (`/settings`), if they are not on already.
2. **Build trellis.cpp** on Builds (`/builds`): pick the *trellis.cpp* project and keep the ref at `latest`. [trellis.cpp](builds.md#trellis) says what a build needs.
3. **Download a set** on Download Models (`/models/browse#generation`), on the *Model sets* tab.
4. **Add an instance** on Models (`/models`), on the *Generation* tab: press *New instance* and choose the build and the GPU. It then shows on the Server page.
5. **Measure it.** An instance can only start once it has a VRAM reservation, so the first *Start* measures for you.

### Measure and the resolution limit { #measure }

*Measure* asks for a resolution: 512, 1024 or 1536. A higher one gives a more detailed model and needs more time and memory. Toolchest then makes one model from a test picture, a character with many small parts, with nothing else on the GPU, and reserves the peak plus 10%. The row shows the result as *measured for up to 1024*, for example. That is the highest resolution the instance takes; to allow more, measure again at a higher one. An instance whose reservation you typed in by hand takes 512 only.

| Resolution | Time on an R9700 | Peak VRAM, Q8 set | Peak VRAM, F16 set |
| --- | --- | --- | --- |
| 512 | about 1.5 minutes | 2.4 GiB | about 3.6 GiB |
| 1024 | about 6.5 minutes | 5.6 GiB | about 6.4 GiB |
| 1536 | about 15 minutes | not measured | about 13.4 GiB |

`trellis-server` has no setting that limits its memory. Toolchest watches the test instead, and stops it when it needs more than the card can give the instance.

Each instance keeps its temporary files in a folder of its own, `gen-instances/<instance>/tmp` in the data folder, which toolchest empties at each start. Deleting the instance deletes that folder too.

## Try it { #try-it }

A measured 3D instance has a **Try it** button on the Server page. Choose a picture, or drop one on the dialog, and press **Make 3D model**. A stopped instance starts on its own. The dialog says what the engine is doing, from *Finding the rough shape* to *Reducing and packing the model*.

The finished model appears in the dialog. Drag to turn it, scroll or pinch to zoom, and press **Download GLB** to save it. The file is named after the picture and the seed, such as `goblin-s42.glb`.

You can leave everything but the picture as it is. These are the settings you are most likely to change:

- **Resolution** starts at 1024, or at the instance's limit when that is lower. The ones above the limit are off until you [measure](#measure) at them.
- **Faces** is the most triangles the model may have.
- **Seed** picks one of many possible models. When the first one has an odd back, try another seed.

*More options* has the texture's size and format, a normal map, how the background is taken out, and the UV layout.

Closing the dialog does not stop the job; open it again to see where it is. **Cancel job** does stop it. `trellis-server` cannot stop a model once it has begun, so toolchest restarts it, and the next job starts as soon as it answers again.

## Pictures that work { #pictures }

- **One object, all of it in view.** What is cut off at the edge is cut off in the model.
- **A plain or a transparent background.** Toolchest keeps the transparency of a picture that has some. For any other picture, the BiRefNet model takes the background out.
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

## Limits { #limits }

- **A complex object can need more than the reservation.** The memory a model takes depends on the picture as well as the resolution, so an object even more complex than the test character can go past what Measure saw.
- **Very complex objects can get a softer texture at 1536.** The engine then paints them with its smaller texture model. The shape stays as detailed and the texture image as large, but the texture itself shows less.
- **Not every GPU is tested.** We have run it on a Radeon AI PRO R9700 with ROCm. CUDA is not tested yet, and nobody has tried a Metal build with toolchest.

## Licenses { #license }

TRELLIS.2 and the BiRefNet background model are under the MIT License. The image encoder, DINOv3, is not: it has Meta's [DINOv3 License](https://ai.meta.com/resources/models-and-libraries/dinov3-license). That license does not allow military or warfare purposes, nuclear applications, espionage, or work on guns and illegal weapons, and it asks you to name DINOv3 in research you publish with it. Read it before you use the models in a product.
