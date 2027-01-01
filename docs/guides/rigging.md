# Rigging 3D models

A 3D character from a generator is a statue. To make it walk, it needs a *rig*: a skeleton inside the model, and skin weights that say how much each point of the surface follows each bone. Toolchest can add both. A GLB file goes in, and the same model comes out with its shape, materials and textures unchanged and a skeleton inside, ready for Blender or a game engine.

The work is done by the SkinTokens model, which runs on [skin-tokens.cpp](https://github.com/localai-org/skin-tokens.cpp).

![A cartoon blacksmith in an apron, arms held away from his body, on a white background](../assets/rigging/blacksmith.png){ width="240" }

![The rigged 3D model made from that picture: standing, lifting both arms, lifting one leg, and turning his trunk](../assets/rigging/blacksmith-motion.png)

We made the picture with [Ming-Image 0.2](generation.md#ming-image), turned it into a [3D model](3d-models.md) at resolution 512 with a limit of 25,000 triangles, and rigged that model with seed 0. The skeleton has 34 joints, and the apron follows the leg that lifts it.

## Set it up { #setup }

1. **Turn on generation backends** in Settings (`/settings`), if they are not on already.
2. **Build skin-tokens.cpp** on Builds (`/builds`). There is one version to choose, and [Builds](builds.md#skintokens) says what the build needs.
3. **Download the set** on Download Models (`/models/browse#generation`), on the *Model sets* tab: **SkinTokens F16**, 1.25 GB.
4. **Add an instance** on Models (`/models`), on the *Generation* tab. Press *New instance*, then choose the build and the GPU.
5. **Measure it** on the Server page. This rigs a test character, takes about half a minute, and gives the instance its [VRAM reservation](../gpu/reservations.md#measure): 5.5 GiB on both cards we have tried, a Radeon AI PRO R9700 and a GeForce RTX 5080.

There is no *Start* button, because there is no server to start. The engine runs once for each model and then ends. Between jobs it uses no GPU memory. Whether an LLM may use the reserved part of the card in the meantime depends on [taking turns](../gpu/taking-turns.md#take-turns), as for every generation instance. [Generation](generation.md#rigging) has more about how a rigging instance behaves.

## Rig a model in the browser { #try-it }

There are two ways in, and both open the same dialog:

- **Rig it** is next to the download link of a finished model in the [3D dialog](3d-models.md#try-it). It rigs that model, so you can go from a picture to a rigged character without saving a file in between.
- **Try it** on the row of a rigging instance takes a GLB file from your computer. Choose it, or drop it on the dialog.

Press **Rig model**. A character takes about 20 seconds on a Radeon AI PRO R9700 and about 10 on a GeForce RTX 5080, and up to twice as long when the skeleton gets many joints.

The result then moves in the dialog: first the arms, then the left leg, the right leg, and at last the trunk and the neck. That motion is only a test and is not in the file you download. Turn off **Test motion** to see the model as it is saved.

**Download GLB** saves it under the name of the source and the seed of the rig, such as `goblin-s7-rigged.glb`. **Bone names** changes the names in that file and needs no new run; [Bone names](#bone-names) says which to take.

Closing the dialog does not stop the job. Open it again to see where it is, or press **Cancel job** to end it. Finished rigs are deleted after 24 hours, like all generation jobs.

## Models that work well { #models }

- **One character, all of it in the model.** Two figures, or a figure on a base, get one skeleton between them.
- **Arms away from the body.** When an arm touches the chest, the two are hard to tell apart. The blacksmith above stands in an *A-pose*, with his arms halfway down. A *T-pose*, with the arms straight out to the sides, worked just as well in our tests:

    ![A cartoon boy in a T-pose, and the same model with both arms lifted above his head](../assets/rigging/t-pose.png)

- **Empty hands, and no cape or long hair.** The model does not know that a sword is stiff. It often gives the points of a held thing to several bones, and then the thing bends when the arm moves. This goblin's mace fell apart with all four seeds we tried, while the goblin itself moved well:

    ![A goblin with a mace, and the same model with the arm lifted and the head of the mace torn into pieces](../assets/rigging/goblin-mace.png)

- **A moderate number of faces.** A limit of 25,000 in the 3D dialog suits most characters, and it keeps the file small.
- **Animals, too.** A fox, a horse and a bird with open wings each got a skeleton that fits them: four legs and a tail, or wings with a few long bones each. The test motion then lifts the legs or the wings.
- **Living things only.** A chair got more than a hundred joints in one heap under the seat, which no animation can use, and that took two and a half minutes on the R9700. For a door or a lid, set the one bone it needs in Blender.

Put this into the prompt when you make the picture. "Full body, arms away from the body, empty hands, plain white background" goes a long way.

The model does not have to come from a generator. A figure put together from separate parts in Blender works as well: every part follows its bones and none moves out of place.

## Judge a rig, and repair a bad one { #bad-rig }

Watch the test motion and turn the model while it moves. Look at the shoulders, the armpits and the hips, and at everything the character wears or holds. A good rig keeps the parts that do not move still. In a bad one, a piece of the body or a weapon stretches, or it follows the wrong limb.

What to try, in this order:

1. **Another seed.** Type a number, or leave the field empty for a random one. How much it helps depends on the model. We rigged two characters with ten seeds each. A stone golem with empty hands got the same 34 joints every time, and no result was clearly better than another. A knight with a sword and a cape got eight different skeletons, and two of the ten kept the sword stiff. So try four or five. If they all fail in the same place, as they did with the goblin's mace, change the model instead.
2. **Another pose or another picture.** Move the arms farther from the body, or take the sword out of the hand and add it in Blender or the game engine, attached to the bone of the hand.
3. **Repair it by hand.** The file opens in Blender as a mesh with an armature, and there you can paint the weights of the one part that is wrong.

The same seed gives the same rig, so note it down when you like the result. That holds for one kind of card. On another one the same seed can give another skeleton: with seed 0, the knight got 28 joints on the R9700 and 34 on the RTX 5080.

## Bone names { #bone-names }

For a human-like skeleton, toolchest finds the bones of the body, 22 at most, and names them. The others, such as those of the fingers, get only a number, for example `bone_9`. Choose the names for the tool you go to next:

| Choice | Names | For |
| --- | --- | --- |
| **Mixamo** | `mixamorig:Hips`, `mixamorig:LeftArm` | Animations from Mixamo, and the many retargeting tools for Blender and Unity that know these names |
| **Godot** | `Hips`, `LeftUpperArm` | Godot's humanoid profile, see [Animate it in Godot](#godot) |
| **None** | `bone_0`, `bone_1` | Your own naming |

Names are only half of what an animation needs. They tell a tool which bone is the left arm, but the bones of your character have their own lengths and point in their own directions. So an animation made for another skeleton has to be *retargeted* to this one. Without that, the character twists.

When the dialog says *other skeleton*, toolchest did not find a human-like body, which is normal for an animal or an object. The skeleton is still there, every bone is called `bone_N`, and the choice of names is off.

### Animate it in Godot { #godot }

Godot retargets while it imports. Both the character and the file with the animation need the same few settings, which we tried with Godot 4.8:

1. Double-click the GLB file in the FileSystem dock and choose the *Skeleton3D* node.
2. Under *Retarget*, give it a new *BoneMap* with the profile *SkeletonProfileHumanoid*. Godot then fills in the 22 body bones by itself. It knows the Mixamo names as well as its own; with **None** it finds nothing.
3. When the arms of the character hang down, turn on *Fix Silhouette* under *Rest Fixer*. Most animations start from a T-pose. Our golem rests with its arms at its sides, and without this setting its arms were 60 to 75 degrees away from where the walk wanted them. With it they were within 2 degrees.
4. Press *Reimport*, and play the animation from the one file on the other.

Take an animation whose own skeleton has shoulder bones. With one that had none, the arms of the golem came out wrong.

## Files that are refused { #refused }

Toolchest checks the file before the job joins the queue, and the message says what is wrong. Blender can fix most of these: import the file, change it, and export it as GLB.

| The file… | What to do |
| --- | --- |
| is not a GLB file, or is damaged | Export it again, as one `.glb` file and not as `.gltf` with separate files |
| already has a skeleton | Remove the armature first. Toolchest does not add weights to a skeleton that is there already |
| has an animation | Export it without animations |
| uses Draco or meshopt compression, quantized positions, or KTX2 textures | Turn compression off in the exporter |
| uses textures that are not inside the file | Export with the textures included |
| has points, lines or triangle strips | Export plain triangles |
| has a mirrored part (a negative scale) | Apply the scale in Blender (`Ctrl+A`, *Scale*) |
| has more than 4,096 separate parts | Join them into fewer objects |
| has more than 4,194,304 vertices or 8,388,608 triangles, or is larger than 256 MiB | Reduce it first |

## The API { #api }

Clients use [`/v1/3d/rig/jobs`](../api.md#rig-jobs). This goes from a picture to a rigged character:

```bash
curl $BASE/v1/3d/jobs -F image=@goblin.png -F faces=25000 -F seed=42
# {"id": "3f9c0a12b4d5e6f7", "status": "running", …}
curl $BASE/v1/3d/jobs/3f9c0a12b4d5e6f7      # until status is succeeded
curl $BASE/v1/3d/rig/jobs -F job=3f9c0a12b4d5e6f7 -F seed=7
# {"id": "9a41c0de77b25f08", "status": "running", …}
curl $BASE/v1/3d/rig/jobs/9a41c0de77b25f08  # until status is succeeded
curl -o goblin-rigged.glb "$BASE/v1/3d/rig/jobs/9a41c0de77b25f08/model?bone_names=godot"
```

To rig a file of your own, send `-F file=@knight.glb` instead of `job`. The [API page](../api.md#rig-jobs) has every field.

## Limits { #limits }

- **No animations.** The result is a character that can be animated. The motion has to come from somewhere else.
- **No weights for a skeleton you already have.** A model with a skeleton is refused.
- **It needs a GPU.** On the CPU the same work would take many minutes, so toolchest stops the engine when it finds no GPU.
- **Not every GPU is tested.** We have run it on a Radeon AI PRO R9700 with ROCm and with Vulkan, and on a GeForce RTX 5080 with CUDA. Nobody has tried Metal with toolchest yet.
- **Not every tool is tested.** A walk made for another skeleton plays well on a rigged character in Godot and in Blender. We have not tried Unity or Unreal Engine, nor an animation from Mixamo itself.
- **Not every browser is tested.** The dialog works in Chromium and Firefox. We have not tried it in Safari.

## Licenses { #license }

skin-tokens.cpp is under the Apache License 2.0, and the SkinTokens weights are under the MIT License. Neither limits what you do with your rigged models.

The pictures on this page: the blacksmith and the boy were made with Ming-Image 0.2, which is under the MIT License. The goblin is the test picture of trellis.cpp, © 2026 Piotr Wilkin, MIT License.
