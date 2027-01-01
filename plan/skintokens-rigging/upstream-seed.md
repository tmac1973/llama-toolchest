# The `--seed` option for skin-tokens.cpp

The text and the patch for a pull request to
[localai-org/skin-tokens.cpp](https://github.com/localai-org/skin-tokens.cpp).
**Nothing is sent yet.** The fork, the push and the pull request wait for the
user's approval of this text.

The patch is for `main` at `43aac7b` (checked on 2027-01-01: still the newest
commit, and no open pull request or issue is about a seed). It has only the
`--seed` option. Toolchest's own patch also prints the device and downloads
nlohmann/json. Those two changes are for toolchest and are not offered.

## The rule about AI assistance

skin-tokens.cpp has no rules for contributions. LocalAI, the main project of
the same team, has them in
[`.agents/ai-coding-assistants.md`](https://github.com/mudler/LocalAI/blob/master/.agents/ai-coding-assistants.md):

- A change made with the help of an AI gets a line `Assisted-by: NAME:MODEL` in
  its commit message.
- The AI does not add `Signed-off-by` or `Co-Authored-By` for itself.
- The person who sends the change has read and understood every line, and takes
  the responsibility for it.

The rule is not written down in skin-tokens.cpp itself. Whether the commit gets
the line is the user's decision, together with the approval of the text.

## Title

> Add a --seed option to the CLI

## Text

> `generation_options` already has a `seed`, and the C API exposes it, but
> `skintokens-cli` has no way to set it, so the CLI always samples with seed 0.
>
> This adds `--seed N` to `rig`, `skin` and `bind`, next to `--max-tokens`. The
> default stays 0, so nothing changes for existing calls. The README gets a
> short paragraph about it.
>
> Why it is useful: for some characters another seed gives a noticeably
> different skeleton. In ten runs on a knight holding a sword, two seeds kept
> the sword rigid and the others bent it. Without the option you have to write
> your own caller to try that.
>
> Tested `rig` with a Vulkan build on Linux (RADV), with the F16 models and
> `--beams 4`:
>
> - no `--seed` and `--seed 0` write the same file, byte for byte;
> - `--seed 1` writes a different file, and the same one when it is run again;
> - `ctest` passes, and a build without Vulkan passes it too.
>
> `skin` and `bind` read the same options, but I have not run them with a seed.

## Patch

```diff
diff --git a/README.md b/README.md
index b683562..372f52b 100644
--- a/README.md
+++ b/README.md
@@ -94,6 +94,10 @@ rigging model—results are strongest on shapes resembling its training
 distribution. `--postprocess` enables the upstream surface-locality heuristic;
 omit it to preserve the raw learned weights exactly.
 
+`--seed N` sets the seed of the sampler (the default is 0). The same seed gives
+the same file again on the same backend. Another seed can give another skeleton,
+which helps when a result bends in the wrong place.
+
 ## Generate skin weights for an existing skeleton
 
 Use `skin` when the armature already exists. A single rigged GLB can provide
diff --git a/src/cli.cpp b/src/cli.cpp
index 795c859..512040b 100644
--- a/src/cli.cpp
+++ b/src/cli.cpp
@@ -13,11 +13,11 @@ void usage() {
               << "  skintokens-cli inspect MODEL_DIR [--device auto|cpu|vulkan]\n"
               << "  skintokens-cli rig MODEL_DIR MESH.{glb,t2mesh} OUTPUT.glb"
                  " [--device auto|cpu|vulkan] [--postprocess]"
-                 " [--beams N] [--temperature F] [--max-tokens N]\n"
+                 " [--beams N] [--temperature F] [--max-tokens N] [--seed N]\n"
               << "  skintokens-cli skin MODEL_DIR MESH.{glb,t2mesh} SKELETON.glb OUTPUT.glb"
                  " [--device auto|cpu|vulkan] [--fit none|global|articulated]"
                  " [--retarget-soma-to-mixamo52]"
-                 " [--postprocess] [--beams N] [--temperature F] [--max-tokens N]\n"
+                 " [--postprocess] [--beams N] [--temperature F] [--max-tokens N] [--seed N]\n"
               << "  skintokens-cli glb-info FILE.glb\n"
               << "  skintokens-cli retarget-check SOMA30.glb [MIXAMO52.glb]\n"
               << "  skintokens-cli retarget-generated GENERATED.glb SOMA30.glb OUTPUT.glb"
@@ -29,7 +29,7 @@ void usage() {
                  " [--fit none|global|articulated]"
                  " [--target-rig soma30|mixamo52]"
                  " [--postprocess]"
-                 " [--beams N] [--temperature F] [--max-tokens N]\n";
+                 " [--beams N] [--temperature F] [--max-tokens N] [--seed N]\n";
 }
 
 skintokens::device_kind parse_device(std::string_view value) {
@@ -215,6 +215,7 @@ int main(int argc, char ** argv) {
         else if (std::string_view{argv[i]} == "--beams") generation.beams = static_cast<std::uint32_t>(std::stoul(argv[++i]));
         else if (std::string_view{argv[i]} == "--temperature") generation.temperature = std::stof(argv[++i]);
         else if (std::string_view{argv[i]} == "--max-tokens") generation.max_tokens = std::stoul(argv[++i]);
+        else if (std::string_view{argv[i]} == "--seed") generation.seed = std::stoull(argv[++i]);
     }
     if (argc > 3 && std::string_view{argv[argc - 1]} == "--geometric") generation.geometric_only = true;
     if (argc > 3 && std::string_view{argv[argc - 1]} == "--no-fit") fit = skintokens::skeleton_fit::none;
```
