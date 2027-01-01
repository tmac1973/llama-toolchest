# Phase 03 — GLB code for rigs

**Depends on:** nothing · **Enables:** Phase 04 (the Measure mesh goes through it), Phase 05 (jobs) and Phase 06 (the preview)

## Goal

`internal/glb` can read the mesh of a GLB file, write the plain file the engine gets, take the skeleton and the weights from the engine's answer, and add them to the original file. It can name the bones of a human-like skeleton and add a test motion for the preview. All of it is plain Go with no GPU, and nothing calls it yet.

## Files touched

- `internal/glb/file.go` (new) — split a GLB file into its JSON and its binary part, and write one. `Read` in `glb.go` uses it.
- `internal/glb/mesh.go` (new) — the checks, and the mesh in scene coordinates.
- `internal/glb/rig.go` (new) — read the engine's file, add a rig.
- `internal/glb/bones.go` (new) — the body-part rule and the names.
- `internal/glb/motion.go` (new) — the test motion.
- `internal/glb/matrix.go` (new) — points and transforms, which the four files above share.
- `internal/glb/*_test.go`, `internal/glb/testdata/` (new) — tests. `testdata/hand-test-skeletons.json` is a copy of [hand-test-skeletons.json](hand-test-skeletons.json) in this folder: for each of the 28 skeletons the parents, the positions, and the joint of each body part.

## Steps

1. **Keep what is not understood.** The JSON part is read into `map[string]any` with `json.Number`, changed in place, and written again. Fields and extensions that this package does not know stay as they are. The binary part only grows at its end.
2. **Checks.** `ParseMesh(b) (*Mesh, error)`. A refusal is a `*Refusal{Code, Message}`, so that Phase 05 can answer with the code. The checks run in this order, and the first one that fails decides. Nothing large is read or put into memory before step 6 has passed.

   | Step | Code | When |
   |---|---|---|
   | 1 | `bad_glb` | Not a whole GLB 2.0 file; a JSON part above 16 MiB, which is checked before it is read, because JSON that is read takes much more memory than its text: about 50 times its size when it is mostly empty objects, which is 0.8 GB at the limit; or JSON that cannot be read |
   | 2 | `unsupported_glb` | `extensionsUsed` has `KHR_draco_mesh_compression`, `EXT_meshopt_compression`, `KHR_texture_basisu` or `EXT_mesh_gpu_instancing`, required or not; `extensionsRequired` has anything but `EXT_texture_webp`, `KHR_texture_transform` or a `KHR_materials_…` name (this covers quantized files); a buffer outside the file; an entry of `images` with a `uri` that is not a `data:` address, so a web address or a file name, because the viewer would load it |
   | 3 | `already_rigged` | The file has `skins`, or a primitive has `JOINTS_0` |
   | 3 | `has_animation` | The file has `animations`; adding a skeleton would make them wrong |
   | 4 | `unsupported_glb` | A sparse position or index accessor; positions that are not float; a primitive that is not made of triangles (mode 4) |
   | 5 | `bad_glb` | No scene; a node that is listed as a child more than once, or a scene root that is also a child or is listed twice; a broken index, which includes a node with a `skin`, because the file has no skins at this point; or a position or index accessor without a buffer view or longer than its data |
   | 6 | `no_triangles` | The scene shows no triangle |
   | 6 | `too_many_vertices` | More than 4,194,304 vertices |
   | 6 | `too_many_triangles` | More than 8,388,608 triangles. Many nodes can show one mesh, so a small file can stand for a huge one. Both numbers are added up from the counts of the accessors |
   | 6 | `unsupported_glb` | More than 4,096 parts, where a part is one primitive in one node. Each part gets entries of its own in the result, however small it is |
   | 6 | `unsupported_glb` | Another scene shows the same meshes as the default one. The skeleton goes into the default scene only |
   | 6 | `unsupported_glb` | Nodes share meshes whose JSON entries are so long that their copies (step 6) would add more than 16 MiB. An entry can have any text in `extras` |
   | 7 | `unsupported_glb` | A node that mirrors its mesh |
   | 7 | `bad_glb` | A node matrix that is not a plain transform, or one that is too large for 32-bit numbers; an index beyond the last vertex, or a position that is not a finite number, before or after the node transforms |

   The node rule of step 5 is checked before anything walks the scene. It makes the nodes a real tree, so a walk visits each node once. Without it, 60 nodes that each list the next one twice would give 2^60 paths.
   An accessor without a buffer view is allowed where the rig does not use it, for example for morph targets.
3. **The mesh.** Walk the default scene (`scene`, or the first one) depth first. For each node with a mesh, and each primitive of it, read the positions, multiply them by the node's world matrix, and add them to one list. Add the indices with the right offset. A primitive without indices gets 0, 1, 2 and so on. Remember for each (node, primitive) where its vertices start.
4. **The engine's input.** `(*Mesh) EngineFile() []byte`: one scene, one node, one mesh, one primitive with `POSITION` (float) and `indices` (unsigned int). No normals: the engine calculates its own from the triangles.
5. **The engine's answer.** `ReadRig(b, mesh) (*Rig, error)` reads the one skin: the parent and the position of each joint, the inverse bind matrices, and `JOINTS_0` and `WEIGHTS_0` per vertex. It fails when:
   - the positions or the triangles are not the ones sent ("the engine changed the mesh"). Positions are compared as numbers, not as bytes, because the engine turns -0 into 0,
   - there is not exactly one root joint at the top of the scene, or a parent is out of range or comes after its child,
   - a joint has a rotation, a scale or a matrix. Step 6 writes only the position, so such a joint would change the rest pose,
   - there are more than 1,024 joints (the tests had 28 to 67), or an inverse bind matrix is not a plain transform,
   - a joint index is out of range, a weight is not a finite number or is negative, or the weights of a vertex add up to less than 0.99 or more than 1.01.
   A joint index whose weight is 0 is set to 0, as glTF asks.
6. **Add the rig.** `(*Mesh) WithRig(rig, names) ([]byte, error)`:
   - Each primitive gets its part of the joints (unsigned short) and weights (float) as new accessors. Shared accessors of the input are not touched.
   - The joints become new nodes, translation only, under the scene. The engine's own one-frame animation is left out.
   - One skin per mesh node, because its inverse bind matrices are the engine's matrix times the node's world matrix. glTF ignores the transform of a node that has a skin, so this keeps the part in place.
   - A mesh node that has a parent or a transform of its own gives its mesh to a new node directly under the scene, with its name and its morph target weights. Nodes that share a mesh get a copy of the mesh entry each; the copies use the same geometry. A node that the default scene does not show keeps the original.
   - A TRELLIS.2 file has one node with no transform, so there the result is the input plus one skin.
7. **Body parts.** `Humanoid(rig) (map[int]Part, bool)`. The rule was tried in Python on the 28 skeletons of the hand test and the seed test, and found all 22 parts in each of them.
   - *Chains*: a chain goes from a joint to its child. Where a joint has several children and exactly one of them has children of its own, the chain follows that one. The others are extra joints and get no name: one knight has such a joint at an upper arm, next to the lower arm. In every other case with several children the chain ends, so it does not follow a hand with several fingers.
   - *Hips*: the one root.
   - *Trunk*: the one child chain of the hips that ends at a joint with three or more children, two to five joints long. That last joint must be above the hips by at least its sideways distance from them, so the trunk stands at 45° or steeper. In the hand test it stood at 85 to 90°; an animal's back lies flat. The first joint is Spine, the last is the chest, and the middle one (rounded down) is between them. A trunk of two joints has no middle one.
   - *Legs*: of the other child chains of the hips with at least three joints, the two whose third joint is lowest, both below the hips. Joints one to four are upper leg, lower leg, foot and toes. When the chain ends at the foot and the foot has children, the toes are the child that is farthest from the foot sideways; the other one is a heel. The toes may be missing.
   - *Arms*: the two child chains of the chest with at least four joints: shoulder, upper arm, lower arm, hand. There must be exactly two.
   - *Neck and head*: of the chest's other child chains, the one that ends highest. Its first joint is the neck and its last is the head. A chain of one joint is the head. Known limit: a neck with two end joints counts as the head, and the neck gets no name. No skeleton so far has one. Without any such chain the skeleton is not human-like.
   - *Left and right*: the front is the average direction from foot to toes on the ground, or +Z when there are no toes. Left is up × front. The **upper** arm and the upper leg decide the side, not the hand: the knight's hands cross.
   - When a step does not fit, the skeleton is not human-like, and no joint gets a name.
8. **Names.** `Names(rig, scheme) []string` with `mixamo`, `godot` or `none`. A joint without a part keeps `bone_N`.

   | Part | Mixamo (`mixamorig:` +) | Godot |
   |---|---|---|
   | Hips | Hips | Hips |
   | Trunk, 3 or more joints | Spine, Spine1, Spine2 | Spine, Chest, UpperChest |
   | Trunk, 2 joints | Spine, Spine1 | Spine, Chest |
   | Neck, head | Neck, Head | Neck, Head |
   | Arm, left | LeftShoulder, LeftArm, LeftForeArm, LeftHand | LeftShoulder, LeftUpperArm, LeftLowerArm, LeftHand |
   | Leg, left | LeftUpLeg, LeftLeg, LeftFoot, LeftToeBase | LeftUpperLeg, LeftLowerLeg, LeftFoot, LeftToes |

   `Rename(b, scheme) ([]byte, error)` changes the joint names of a file that `WithRig` wrote. It finds the joints through the skin and works out the parts again, so nothing else has to be stored.
9. **Test motion.** `WithTestMotion(b) ([]byte, error)` adds one animation, "Test motion", to a file that `WithRig` wrote. It has 4 seconds, loops, and starts and ends in the rest pose. The joints have no rotation of their own, so every angle is around a world axis, with the front from step 7.
   - Human-like, one second each: both upper arms 40° up and back to the rest pose, around the front axis, with the lower arms bent 50° more around the same axis; the left, then the right upper leg 40° forward with the lower leg bent 60° back; the middle trunk joint leaning 15° and the neck turning 25° to each side. With a trunk of two joints, the chest leans.
   - Any other skeleton: every joint except the root swings 12° to each side around the front axis, and children start a little later than their parents. A root that is alone swings itself, because an animation needs at least one movement.
10. **Tests.**
    - `EngineFile` of a hand-made file with two nodes, a shared mesh, a scaled parent and a primitive without indices has the right positions, and `WithRig` puts every part back: in the rest pose, joint matrix × vertex gives the same world position as before, within 1e-4.
    - Everything that was in the JSON before is still there after `WithRig`, and the old binary part is the start of the new one.
    - Each refusal in the table, from a small file made in the test. Also a Draco file whose accessors have no buffer view, which is `unsupported_glb` and not `bad_glb`; 60 nodes that each list the next one twice, and a JSON part above the limit, which are both refused in under a second; and a file with a morph target accessor that has no buffer view, which is accepted.
    - `ReadRig` refuses a moved vertex, a changed triangle, two roots, a wrong joint index and wrong weights.
    - `Humanoid` on the 28 stored skeletons: the same 22 joints as in the file. Also on copies that are turned by 90°, 180° and 270°: left stays left. Also on copies with one extra joint at each body part except the neck, the head and the toes: the same 22 joints. Not human-like: a hand-made four-legged skeleton with a neck, a single chain, and the golem without its two shoulder joints, where the fingers must not become hands.
    - `Rename` from each scheme to each other gives the same file as naming it directly.
    - `WithTestMotion`: the first and the last key are the rest pose, all rotations have length 1, and the file without the animation has the same skin.
    - A fuzz test for `ParseMesh` and `ReadRig`: no panic and no huge allocation from a small file. Every length is checked against the size of the file, and the totals against the limits, before memory is taken. One test has a small file with one large mesh that 10,000 nodes show.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./internal/glb/`; `go test -fuzz=FuzzParseMesh -fuzztime=30s -fuzzminimizetime=20x ./internal/glb/`, and the same for `FuzzReadRig`.

Without `-fuzzminimizetime`, Go uses up to a minute to make each interesting input smaller. The 30 seconds then pass with almost no tests: one run here had 29 instead of a million. Look at the number of `execs`, not only at `PASS`.

## Test plan

- The automated tests above.
- By hand, without a GPU, while the files of the hand test still exist: add the engine's rigs of the golem and the knight to their input files with the Go code. Open one result in Blender: it is textured, and the limbs bend. If the files are gone, leave this check out here: Phase 05 makes the same check with new ones.

## Commit

`feat(glb): add a skeleton and skin weights to a GLB file`

## Rollback

Revert the commit. Until Phase 04 nothing uses the new code. `Read` keeps its behaviour, which its old tests check.
