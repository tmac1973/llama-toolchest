# Changelog

## [2.84.0](https://github.com/tmac1973/llama-toolchest/compare/v2.83.0...v2.84.0) (2027-01-02)


### Features

* **radiance:** pick the repo config that fits the GPUs, and simplify the dialog ([#1130](https://github.com/tmac1973/llama-toolchest/issues/1130)) ([1c681f7](https://github.com/tmac1973/llama-toolchest/commit/1c681f751e70184024eb66832867e088fda52e94))

## [2.83.0](https://github.com/tmac1973/llama-toolchest/compare/v2.82.0...v2.83.0) (2027-01-01)


### Features

* **api:** rig 3D models with /v1/3d/rig/jobs ([#1113](https://github.com/tmac1973/llama-toolchest/issues/1113)) ([0a2f989](https://github.com/tmac1973/llama-toolchest/commit/0a2f9896fb77b48a30244493ab4709bc561399c7))
* **builder:** build skin-tokens.cpp for rigging 3D models ([#1103](https://github.com/tmac1973/llama-toolchest/issues/1103)) ([d92a461](https://github.com/tmac1973/llama-toolchest/commit/d92a461d562885c2c92522d06c6ba41408aa0ad5))
* **generation:** add SkinTokens rigging to the catalog ([#1106](https://github.com/tmac1973/llama-toolchest/issues/1106)) ([ebc9d5b](https://github.com/tmac1973/llama-toolchest/commit/ebc9d5b46b90ece212dc61f4192036527ab0cf0f))
* **generation:** allow 121-frame 720p HunyuanVideo on sd.cpp builds with the CONCAT fix ([#1114](https://github.com/tmac1973/llama-toolchest/issues/1114)) ([50e082d](https://github.com/tmac1973/llama-toolchest/commit/50e082dc22ac8b6883445a43c19cad89ea2aaf2c))
* **generation:** run skin-tokens.cpp once per job, with Measure ([#1108](https://github.com/tmac1973/llama-toolchest/issues/1108)) ([03d0793](https://github.com/tmac1973/llama-toolchest/commit/03d0793d69c0b4fc6c4307fec059a22a9f3e6249))
* **glb:** add a skeleton and skin weights to a GLB file ([#1107](https://github.com/tmac1973/llama-toolchest/issues/1107)) ([39e9f53](https://github.com/tmac1973/llama-toolchest/commit/39e9f53fc189ebd0e1e1254f2bd11be306fdc446))
* **radiance:** download models that a repo has in parts ([#1126](https://github.com/tmac1973/llama-toolchest/issues/1126)) ([#1127](https://github.com/tmac1973/llama-toolchest/issues/1127)) ([4a0cc23](https://github.com/tmac1973/llama-toolchest/commit/4a0cc230363c306197405924a367d8cbe0495239))
* **radiance:** filter the model search by publisher ([#1110](https://github.com/tmac1973/llama-toolchest/issues/1110)) ([#1112](https://github.com/tmac1973/llama-toolchest/issues/1112)) ([85bcac6](https://github.com/tmac1973/llama-toolchest/commit/85bcac602cd679b52f3ff66c1dd19500c5ddd5cf))
* **radiance:** offer new builds of images other than the stock one ([#1110](https://github.com/tmac1973/llama-toolchest/issues/1110)) ([#1125](https://github.com/tmac1973/llama-toolchest/issues/1125)) ([1876e7e](https://github.com/tmac1973/llama-toolchest/commit/1876e7e5f1ad7d2f56b693c826546d4a2300d8f4))
* **radiance:** offer the image that a model card names ([#1110](https://github.com/tmac1973/llama-toolchest/issues/1110)) ([#1122](https://github.com/tmac1973/llama-toolchest/issues/1122)) ([5b53f63](https://github.com/tmac1973/llama-toolchest/commit/5b53f63a34b8bc893a4282b580339682021345aa))
* **radiance:** remove the curated model list ([#1110](https://github.com/tmac1973/llama-toolchest/issues/1110)) ([#1117](https://github.com/tmac1973/llama-toolchest/issues/1117)) ([9085ca7](https://github.com/tmac1973/llama-toolchest/commit/9085ca714ade2919add1db31fc7f1b0354fbec01))
* **radiance:** take the instance settings of a model card ([#1110](https://github.com/tmac1973/llama-toolchest/issues/1110)) ([#1115](https://github.com/tmac1973/llama-toolchest/issues/1115)) ([dcec39e](https://github.com/tmac1973/llama-toolchest/commit/dcec39eeaaf65563268d546fcf5ff6543945c861))
* **web:** rig 3D models on the Server page, with docs ([#1118](https://github.com/tmac1973/llama-toolchest/issues/1118)) ([ac1d3e9](https://github.com/tmac1973/llama-toolchest/commit/ac1d3e9e426bb8c8aa669a7946516cf60cd97048))


### Bug Fixes

* **generation:** say that Measure changed an ACE Music reservation ([#1109](https://github.com/tmac1973/llama-toolchest/issues/1109)) ([6c40e7d](https://github.com/tmac1973/llama-toolchest/commit/6c40e7d140c3a391900fc9efd463facd1ab0b0bd))
* **radiance:** fix what the community models field test found ([#1110](https://github.com/tmac1973/llama-toolchest/issues/1110)) ([#1128](https://github.com/tmac1973/llama-toolchest/issues/1128)) ([43ca75d](https://github.com/tmac1973/llama-toolchest/commit/43ca75d51463edd84b7e66a009903c6aa8d84e38))
* **server:** set up the job queue before the watchers start ([#1123](https://github.com/tmac1973/llama-toolchest/issues/1123)) ([727067b](https://github.com/tmac1973/llama-toolchest/commit/727067b786c9e25de6fee52fba100f8e29982442))
* **server:** stop at once when a browser page is open ([#1120](https://github.com/tmac1973/llama-toolchest/issues/1120)) ([0343927](https://github.com/tmac1973/llama-toolchest/commit/0343927b23e25ce48e9e19e80489b13fad40b703))
* **setup:** give engines more time to end at a stop ([#1121](https://github.com/tmac1973/llama-toolchest/issues/1121)) ([66e853c](https://github.com/tmac1973/llama-toolchest/commit/66e853c4de49dbccfaf531497538fcc3259f201f))


### Refactors

* **convert:** remove the hand-kept list of source models ([#1110](https://github.com/tmac1973/llama-toolchest/issues/1110)) ([#1119](https://github.com/tmac1973/llama-toolchest/issues/1119)) ([ad2cb7c](https://github.com/tmac1973/llama-toolchest/commit/ad2cb7ce8752530342869e39a9104ccca0fceb1a))

## [2.82.0](https://github.com/tmac1973/llama-toolchest/compare/v2.81.0...v2.82.0) (2027-01-01)


### Features

* **api:** make 3D models from a picture with /v1/3d/jobs ([#1077](https://github.com/tmac1973/llama-toolchest/issues/1077)) ([#1086](https://github.com/tmac1973/llama-toolchest/issues/1086)) ([72883a4](https://github.com/tmac1973/llama-toolchest/commit/72883a4570073741a56fe8362cd676324023089b))
* **builder:** build trellis.cpp for image to 3D ([#1077](https://github.com/tmac1973/llama-toolchest/issues/1077)) ([#1079](https://github.com/tmac1973/llama-toolchest/issues/1079)) ([5e60d0f](https://github.com/tmac1973/llama-toolchest/commit/5e60d0fd5f0b736497709e84b96d8921082a5d97))
* **generation:** add TRELLIS.2 image to 3D sets to the catalog ([#1077](https://github.com/tmac1973/llama-toolchest/issues/1077)) ([#1081](https://github.com/tmac1973/llama-toolchest/issues/1081)) ([6870345](https://github.com/tmac1973/llama-toolchest/commit/6870345b140c6b00981b210f42afa96b014a5c99))
* **generation:** run trellis-server and measure it at a chosen resolution ([#1077](https://github.com/tmac1973/llama-toolchest/issues/1077)) ([#1082](https://github.com/tmac1973/llama-toolchest/issues/1082)) ([d9cc5a1](https://github.com/tmac1973/llama-toolchest/commit/d9cc5a113ded59f2fb75d2878d7d24938b142432))
* **radiance:** download the radiance-ktq plugin set ([#1076](https://github.com/tmac1973/llama-toolchest/issues/1076)) ([#1096](https://github.com/tmac1973/llama-toolchest/issues/1096)) ([490c514](https://github.com/tmac1973/llama-toolchest/commit/490c51460af3ab3bad52cd377562a2ce45e6a0da))
* **radiance:** refuse a model that no plugin can load ([#1076](https://github.com/tmac1973/llama-toolchest/issues/1076)) ([#1094](https://github.com/tmac1973/llama-toolchest/issues/1094)) ([c9808b5](https://github.com/tmac1973/llama-toolchest/commit/c9808b570deb4b6da8d776ceb82d8dfd0227f555))
* **radiance:** say which models need plugins before the download ([#1076](https://github.com/tmac1973/llama-toolchest/issues/1076)) ([#1099](https://github.com/tmac1973/llama-toolchest/issues/1099)) ([979f2f7](https://github.com/tmac1973/llama-toolchest/commit/979f2f7b78d99bf389e15725768f27af826bec9a))
* **radiance:** update the image and its plugin set together ([#1076](https://github.com/tmac1973/llama-toolchest/issues/1076)) ([#1097](https://github.com/tmac1973/llama-toolchest/issues/1097)) ([b502f1a](https://github.com/tmac1973/llama-toolchest/commit/b502f1a6958aa4919d265ae221e08062e2650b30))
* **radiance:** use a plugin set per instance ([#1076](https://github.com/tmac1973/llama-toolchest/issues/1076)) ([#1095](https://github.com/tmac1973/llama-toolchest/issues/1095)) ([a5a5fff](https://github.com/tmac1973/llama-toolchest/commit/a5a5fff91c9ccd9bf8653d3e7cf973323b8b49f8))
* **web:** try image to 3D on the Server page, with docs ([#1077](https://github.com/tmac1973/llama-toolchest/issues/1077)) ([#1088](https://github.com/tmac1973/llama-toolchest/issues/1088)) ([eba4836](https://github.com/tmac1973/llama-toolchest/commit/eba4836a464637d1132e8c95723539fc22bbd118))


### Bug Fixes

* **3d:** field test on ROCm, Vulkan and CUDA, with fixes ([#1077](https://github.com/tmac1973/llama-toolchest/issues/1077)) ([#1090](https://github.com/tmac1973/llama-toolchest/issues/1090)) ([f7b9500](https://github.com/tmac1973/llama-toolchest/commit/f7b9500431053c9a2a43a05b5b4dc54e58d72b44))
* **generation:** show a set as downloading until it is saved ([#1087](https://github.com/tmac1973/llama-toolchest/issues/1087)) ([ded6933](https://github.com/tmac1973/llama-toolchest/commit/ded6933efe4f2c2e6534973e82f822c18cb1095c))
* **gpu:** start Vulkan builds on the chosen GPU ([#1091](https://github.com/tmac1973/llama-toolchest/issues/1091)) ([e2423d5](https://github.com/tmac1973/llama-toolchest/commit/e2423d572f934bcfd3a9c1990991a26c19d696ee))
* **radiance:** list embedding and reranking models as what they are ([#1101](https://github.com/tmac1973/llama-toolchest/issues/1101)) ([b98d1c2](https://github.com/tmac1973/llama-toolchest/commit/b98d1c2ef744fc534b9e4bc3365eac52e29f8e31))
* **radiance:** say what did not fit, and record the plugin field test ([#1076](https://github.com/tmac1973/llama-toolchest/issues/1076)) ([#1100](https://github.com/tmac1973/llama-toolchest/issues/1100)) ([e01de26](https://github.com/tmac1973/llama-toolchest/commit/e01de265a061e0a9ec5754f6ed5de07277a7642a))
* **radiance:** show why a start failed, and remove a failed instance's container ([#1076](https://github.com/tmac1973/llama-toolchest/issues/1076)) ([#1093](https://github.com/tmac1973/llama-toolchest/issues/1093)) ([af1444b](https://github.com/tmac1973/llama-toolchest/commit/af1444b6a258d6b9188ca1aef586afc55b18e196))
* **setup:** let /rerank through in a secure install and correct the ROCm 10 host message ([#1085](https://github.com/tmac1973/llama-toolchest/issues/1085)) ([b1affe4](https://github.com/tmac1973/llama-toolchest/commit/b1affe4ea6832123fcba98a569164598cdd1618a))
* **strata:** read download states before the disk ([#1083](https://github.com/tmac1973/llama-toolchest/issues/1083)) ([34aeb1a](https://github.com/tmac1973/llama-toolchest/commit/34aeb1a3da16a064f9ca2a868db0c824a17451d2))
* **web:** fit the Radiance and fork tables on a phone ([#1089](https://github.com/tmac1973/llama-toolchest/issues/1089)) ([c7f6b82](https://github.com/tmac1973/llama-toolchest/commit/c7f6b825114f75fd2f7f77f39bd3556afa09e11e))

## [2.81.0](https://github.com/tmac1973/llama-toolchest/compare/v2.80.0...v2.81.0) (2026-12-31)


### Features

* **benchmark:** run benchmarks on Strata models ([#1046](https://github.com/tmac1973/llama-toolchest/issues/1046)) ([#1068](https://github.com/tmac1973/llama-toolchest/issues/1068)) ([34b4bbd](https://github.com/tmac1973/llama-toolchest/commit/34b4bbd6b7f1c0fdfac233bf56af8ddff22daa66))
* **containers:** add a container network without internet ([#1046](https://github.com/tmac1973/llama-toolchest/issues/1046)) ([#1053](https://github.com/tmac1973/llama-toolchest/issues/1053)) ([f584f63](https://github.com/tmac1973/llama-toolchest/commit/f584f6359942ad2cf16775cbff04e3460ac307b1))
* **radiance:** link downloaded models to their Hugging Face model card ([#1048](https://github.com/tmac1973/llama-toolchest/issues/1048)) ([931e2f8](https://github.com/tmac1973/llama-toolchest/commit/931e2f8eda871bf5a101eadacfa4efa8799241fd))
* **radiance:** read model card settings with the keys of Radiance 2.14.0 ([#1071](https://github.com/tmac1973/llama-toolchest/issues/1071)) ([e6bb5fc](https://github.com/tmac1973/llama-toolchest/commit/e6bb5fc64f06778d36032d010e90e258bb3e9e04))
* **settings:** add the Strata switch ([#1046](https://github.com/tmac1973/llama-toolchest/issues/1046)) ([#1058](https://github.com/tmac1973/llama-toolchest/issues/1058)) ([7d8c64a](https://github.com/tmac1973/llama-toolchest/commit/7d8c64ad190699794345ec78611452986ecf7cd4))
* **strata:** download tested builds and missing files ([#1046](https://github.com/tmac1973/llama-toolchest/issues/1046)) ([#1061](https://github.com/tmac1973/llama-toolchest/issues/1061)) ([ecf26e7](https://github.com/tmac1973/llama-toolchest/commit/ecf26e7cba9849b1748936b53bd7d15d16628bd2))
* **strata:** manage Strata instances on the Server page ([#1046](https://github.com/tmac1973/llama-toolchest/issues/1046)) ([#1060](https://github.com/tmac1973/llama-toolchest/issues/1060)) ([e964a0d](https://github.com/tmac1973/llama-toolchest/commit/e964a0d63fa4e2958b85dd192fbef33172d2ee93))
* **strata:** prepare models offline and describe the server's container ([#1046](https://github.com/tmac1973/llama-toolchest/issues/1046)) ([#1057](https://github.com/tmac1973/llama-toolchest/issues/1057)) ([f540753](https://github.com/tmac1973/llama-toolchest/commit/f540753a5ed4fa4a2396375a7f91a28c34425f2a))
* **strata:** run one model on several GPUs ([#1046](https://github.com/tmac1973/llama-toolchest/issues/1046)) ([#1069](https://github.com/tmac1973/llama-toolchest/issues/1069)) ([0af30e7](https://github.com/tmac1973/llama-toolchest/commit/0af30e7ffcd608ef59e983923bc563c15e29364e))
* **strata:** run Strata instances and route their models ([#1046](https://github.com/tmac1973/llama-toolchest/issues/1046)) ([#1059](https://github.com/tmac1973/llama-toolchest/issues/1059)) ([e87a0a8](https://github.com/tmac1973/llama-toolchest/commit/e87a0a8aa13607f7f48ae8558c45331c871c144f))
* **strata:** search Hugging Face for Strata builds ([#1046](https://github.com/tmac1973/llama-toolchest/issues/1046)) ([#1062](https://github.com/tmac1973/llama-toolchest/issues/1062)) ([9d6a010](https://github.com/tmac1973/llama-toolchest/commit/9d6a0103bc5af92ae903d57df65d9a5fa08ba81a))
* **strata:** store Strata instances and recognise model files ([#1046](https://github.com/tmac1973/llama-toolchest/issues/1046)) ([#1055](https://github.com/tmac1973/llama-toolchest/issues/1055)) ([bdda613](https://github.com/tmac1973/llama-toolchest/commit/bdda6130d3d5618fc50885d6eb1acd45386dd6a7))
* **strata:** support host installs with Docker ([#1046](https://github.com/tmac1973/llama-toolchest/issues/1046)) ([#1067](https://github.com/tmac1973/llama-toolchest/issues/1067)) ([9091d4f](https://github.com/tmac1973/llama-toolchest/commit/9091d4fea7d5cfc7e4da45dc52b1cc1b5b30bb61))
* **strata:** update and roll back the Strata image ([#1046](https://github.com/tmac1973/llama-toolchest/issues/1046)) ([#1063](https://github.com/tmac1973/llama-toolchest/issues/1063)) ([3820b65](https://github.com/tmac1973/llama-toolchest/commit/3820b6549e1007a96aa062b34e1042d059f8bf64))


### Bug Fixes

* **engines:** stop crashed engines from filling the disk with core dumps ([#1056](https://github.com/tmac1973/llama-toolchest/issues/1056)) ([6bbb075](https://github.com/tmac1973/llama-toolchest/commit/6bbb075dc12998de71a40e60d224811913a8e04b))
* **images:** refuse a long sd_cpp_extra_args block that can crash sd-server ([#1054](https://github.com/tmac1973/llama-toolchest/issues/1054)) ([1fd2e15](https://github.com/tmac1973/llama-toolchest/commit/1fd2e15ea71476b2ae05473ef2b940a023d961f9))
* **radiance:** download every file a model card's settings name ([#1070](https://github.com/tmac1973/llama-toolchest/issues/1070)) ([c8c2c7d](https://github.com/tmac1973/llama-toolchest/commit/c8c2c7d4090dc16b278c1830a19e6d89415b4c37))
* **radiance:** keep the adapter name of a model card's lora setting ([#1073](https://github.com/tmac1973/llama-toolchest/issues/1073)) ([e108be5](https://github.com/tmac1973/llama-toolchest/commit/e108be59e47a605f40f2b78fe0668b9268b99e56))
* **radiance:** leave out a card's LoRA size keys when no adapter is applied ([#1074](https://github.com/tmac1973/llama-toolchest/issues/1074)) ([29245d7](https://github.com/tmac1973/llama-toolchest/commit/29245d7fcedf1666f6a4729ab7efd726a0edac37))
* **server:** stop a second start before it removes running containers ([#1052](https://github.com/tmac1973/llama-toolchest/issues/1052)) ([682ed73](https://github.com/tmac1973/llama-toolchest/commit/682ed7300a0a99aaf66ca306cf9c94b982cab440))
* **setup:** keep settings and models on an uninstall ([#1066](https://github.com/tmac1973/llama-toolchest/issues/1066)) ([7e05d90](https://github.com/tmac1973/llama-toolchest/commit/7e05d9025967d62d42d725250f6b5421bd09f852))
* **strata:** 256K context on 24 GB cards, and install on Docker before 28.3 ([#1046](https://github.com/tmac1973/llama-toolchest/issues/1046)) ([#1075](https://github.com/tmac1973/llama-toolchest/issues/1075)) ([bf828a7](https://github.com/tmac1973/llama-toolchest/commit/bf828a7048ace95efb529ee6ca488a409423f26b))
* **strata:** keep toolchest reachable on rootless Podman, and test all builds on an R9700 ([#1046](https://github.com/tmac1973/llama-toolchest/issues/1046)) ([#1065](https://github.com/tmac1973/llama-toolchest/issues/1065)) ([d84ea54](https://github.com/tmac1973/llama-toolchest/commit/d84ea5472a23c89da143b0d2d5c6f824d8ff7827))
* **strata:** run the field test on an RTX 5080 and fix what it found ([#1046](https://github.com/tmac1973/llama-toolchest/issues/1046)) ([#1064](https://github.com/tmac1973/llama-toolchest/issues/1064)) ([1d49fdc](https://github.com/tmac1973/llama-toolchest/commit/1d49fdc75ad023967c9020ed97c58526efb93a20))
* **strata:** say why images or the draft model are off ([#1046](https://github.com/tmac1973/llama-toolchest/issues/1046)) ([#1072](https://github.com/tmac1973/llama-toolchest/issues/1072)) ([94a7b73](https://github.com/tmac1973/llama-toolchest/commit/94a7b730f8ad37d7b7d87da6e2e9a1b944581dd3))


### Refactors

* **engines:** share the code that runs Basalt instances ([#1046](https://github.com/tmac1973/llama-toolchest/issues/1046)) ([#1051](https://github.com/tmac1973/llama-toolchest/issues/1051)) ([c1b94a4](https://github.com/tmac1973/llama-toolchest/commit/c1b94a441716ba6e474f383c698a6a569e8799e4))

## [2.80.0](https://github.com/tmac1973/llama-toolchest/compare/v2.79.0...v2.80.0) (2026-12-27)


### Features

* **basalt:** add the tested Basalt models and the field test ([#1010](https://github.com/tmac1973/llama-toolchest/issues/1010)) ([#1025](https://github.com/tmac1973/llama-toolchest/issues/1025)) ([bb61f3f](https://github.com/tmac1973/llama-toolchest/commit/bb61f3f544977b110c6bf9150349e68dd4607c1d))
* **basalt:** describe Basalt's container and check its config ([#1010](https://github.com/tmac1973/llama-toolchest/issues/1010)) ([#1018](https://github.com/tmac1973/llama-toolchest/issues/1018)) ([79ff1fe](https://github.com/tmac1973/llama-toolchest/commit/79ff1fe4df672674c47799172f7e427940e0fa83))
* **basalt:** download and search Basalt models ([#1010](https://github.com/tmac1973/llama-toolchest/issues/1010)) ([#1023](https://github.com/tmac1973/llama-toolchest/issues/1023)) ([830bdb0](https://github.com/tmac1973/llama-toolchest/commit/830bdb0e125d5e7c18a25c9f86c51c0770f97782))
* **basalt:** manage Basalt instances on the Server page ([#1010](https://github.com/tmac1973/llama-toolchest/issues/1010)) ([#1022](https://github.com/tmac1973/llama-toolchest/issues/1022)) ([2a9d60b](https://github.com/tmac1973/llama-toolchest/commit/2a9d60bdf83518d2ad05fb71929714b90f89acd2))
* **basalt:** run Basalt instances and route their models ([#1010](https://github.com/tmac1973/llama-toolchest/issues/1010)) ([#1021](https://github.com/tmac1973/llama-toolchest/issues/1021)) ([28e77f9](https://github.com/tmac1973/llama-toolchest/commit/28e77f9e01d61172abf3f8069205139eb2fcbc01))
* **basalt:** store instances and write Basalt's config ([#1010](https://github.com/tmac1973/llama-toolchest/issues/1010)) ([#1015](https://github.com/tmac1973/llama-toolchest/issues/1015)) ([e3972f9](https://github.com/tmac1973/llama-toolchest/commit/e3972f9c148cd238c8f57f171d17fc53f684c3c6))
* **basalt:** support host installs and finish the Basalt guide ([#1010](https://github.com/tmac1973/llama-toolchest/issues/1010)) ([#1027](https://github.com/tmac1973/llama-toolchest/issues/1027)) ([de5a44e](https://github.com/tmac1973/llama-toolchest/commit/de5a44e62a44a3ccc153e3b462add65915917cac))
* **basalt:** update and roll back the Basalt image ([#1010](https://github.com/tmac1973/llama-toolchest/issues/1010)) ([#1024](https://github.com/tmac1973/llama-toolchest/issues/1024)) ([ff2fa3b](https://github.com/tmac1973/llama-toolchest/commit/ff2fa3b8985ddb2e28fed8abf1745429a60bb5a0))
* **benchmark:** run benchmarks on Basalt models ([#1010](https://github.com/tmac1973/llama-toolchest/issues/1010)) ([#1026](https://github.com/tmac1973/llama-toolchest/issues/1026)) ([7a5b0ae](https://github.com/tmac1973/llama-toolchest/commit/7a5b0aeb6416213d18552b399df9b6337e74a9cb))
* **containerapi:** support read-only root, tmpfs, dropped capabilities and a process limit ([#1010](https://github.com/tmac1973/llama-toolchest/issues/1010)) ([#1014](https://github.com/tmac1973/llama-toolchest/issues/1014)) ([70bf832](https://github.com/tmac1973/llama-toolchest/commit/70bf832b5576e78c6fa514cabcf928d47db1a84f))
* **convert:** add a calibration corpus that is large enough, and a separate score text ([#1042](https://github.com/tmac1973/llama-toolchest/issues/1042)) ([4ca12aa](https://github.com/tmac1973/llama-toolchest/commit/4ca12aafabd5b11443103608f8a04c341a0f9a58))
* **convert:** add maths documents to the general calibration corpus ([#1044](https://github.com/tmac1973/llama-toolchest/issues/1044)) ([68d7799](https://github.com/tmac1973/llama-toolchest/commit/68d7799ff03b2904ee86eca715d089d8571ea452))
* **endpoints:** read context, vision and reasoning from Basalt's model list ([#1010](https://github.com/tmac1973/llama-toolchest/issues/1010)) ([#1012](https://github.com/tmac1973/llama-toolchest/issues/1012)) ([84eb67d](https://github.com/tmac1973/llama-toolchest/commit/84eb67d561763646c18d60b10d108aa4793fcf4a))
* **forks:** bring both Avalon model sets up to its current installer ([#1009](https://github.com/tmac1973/llama-toolchest/issues/1009)) ([ca7b89d](https://github.com/tmac1973/llama-toolchest/commit/ca7b89dcaaee5e0b8ffd2afd08b07081f632c8da))
* **settings:** add the Basalt switch ([#1010](https://github.com/tmac1973/llama-toolchest/issues/1010)) ([#1020](https://github.com/tmac1973/llama-toolchest/issues/1020)) ([b7a1701](https://github.com/tmac1973/llama-toolchest/commit/b7a1701146f92bd9677b18b1026a5be6fa8a6788))


### Bug Fixes

* **benchmarks:** show the 3D surface when a measurement rises steadily ([#1039](https://github.com/tmac1973/llama-toolchest/issues/1039)) ([e3210b8](https://github.com/tmac1973/llama-toolchest/commit/e3210b8d3585378678fdb59c95903a641b5b4e70))
* **convert:** keep the chosen recipe, and finish the 2026-12-26 code audit ([#1036](https://github.com/tmac1973/llama-toolchest/issues/1036)) ([0cafe4e](https://github.com/tmac1973/llama-toolchest/commit/0cafe4e787ec0f1f1185980a58381270aefd4542))
* **convert:** show errors, warnings and suggested changes on the Convert page ([#1032](https://github.com/tmac1973/llama-toolchest/issues/1032)) ([1b8db6f](https://github.com/tmac1973/llama-toolchest/commit/1b8db6f234e322451b317092c459de5cf5d40abf))
* **convert:** stop one conversion from overwriting another model, and keep the recipe in two more cases ([#1040](https://github.com/tmac1973/llama-toolchest/issues/1040)) ([fc91780](https://github.com/tmac1973/llama-toolchest/commit/fc9178053f45fdf8a3c7fa94a6fed5479540dd92))
* **convert:** use real calibration data, and recommend recipes that work ([#1041](https://github.com/tmac1973/llama-toolchest/issues/1041)) ([f1f5fef](https://github.com/tmac1973/llama-toolchest/commit/f1f5fef454b6954dc3a1fe13fa86d13a5719fecc))
* **docker:** let stable-diffusion.cpp start in the ROCm 7.2 image ([#1037](https://github.com/tmac1973/llama-toolchest/issues/1037)) ([8572dc3](https://github.com/tmac1973/llama-toolchest/commit/8572dc385c15a13cb38c10fdbb50f46582432b63))
* **docker:** make the ROCm image build again, and update images and pinned versions ([#1035](https://github.com/tmac1973/llama-toolchest/issues/1035)) ([6140920](https://github.com/tmac1973/llama-toolchest/commit/6140920c345853e02cbfe7df1aa74fb78fe13577))
* **engine-notes:** do not count a requested router stop as an exit ([#1038](https://github.com/tmac1973/llama-toolchest/issues/1038)) ([13036ec](https://github.com/tmac1973/llama-toolchest/commit/13036ec42ec39133949e47bc448d4b7557113089))
* **huggingface:** name the parts of a large upload as Hugging Face does ([#1045](https://github.com/tmac1973/llama-toolchest/issues/1045)) ([07c56cd](https://github.com/tmac1973/llama-toolchest/commit/07c56cd4889177cb90fad666d94bd8a36e8df3d0))
* **huggingface:** never publish a private model to a public repository ([#1033](https://github.com/tmac1973/llama-toolchest/issues/1033)) ([57fef00](https://github.com/tmac1973/llama-toolchest/commit/57fef003f421a52178c48e06f6d44fb0aaa954d2))
* **radconvert:** keep jobs, models and paused instances safe in the converter ([#1030](https://github.com/tmac1973/llama-toolchest/issues/1030)) ([1d40b2a](https://github.com/tmac1973/llama-toolchest/commit/1d40b2a1b0b0b1168c916dadce4e52909dee35c6))
* **radconvert:** recover before the worker starts, and check paths and publishing ([#1031](https://github.com/tmac1973/llama-toolchest/issues/1031)) ([1f1bff7](https://github.com/tmac1973/llama-toolchest/commit/1f1bff7667d438b29dda8ba6f19bf9df9cb1717b))
* **radiance:** cancel a start when its instance is stopped ([#1006](https://github.com/tmac1973/llama-toolchest/issues/1006)) ([2f45ae3](https://github.com/tmac1973/llama-toolchest/commit/2f45ae3fe2e1ee790a30a9f5edb178b5b3eba774))
* **radiance:** keep a stopped instance stopped, and share the code with Basalt ([#1034](https://github.com/tmac1973/llama-toolchest/issues/1034)) ([5351bf6](https://github.com/tmac1973/llama-toolchest/commit/5351bf60653f552bfe899455fbdbcad797730734))
* **radiance:** keep the config check away from other instances' containers ([#1019](https://github.com/tmac1973/llama-toolchest/issues/1019)) ([7e83ac3](https://github.com/tmac1973/llama-toolchest/commit/7e83ac3e5e1c4b96b340c32797cfb7bd103a9cc9))
* **radiance:** never delete the data folder with an instance ([#1016](https://github.com/tmac1973/llama-toolchest/issues/1016)) ([e60f969](https://github.com/tmac1973/llama-toolchest/commit/e60f969d94ce6a94c729c0d3d57be7cd0f63df44))
* **radiance:** wait for a config reload as long as Radiance needs ([#1005](https://github.com/tmac1973/llama-toolchest/issues/1005)) ([54898e2](https://github.com/tmac1973/llama-toolchest/commit/54898e2c5632f84d6df6af502a3241d59b40d217))
* **setup:** give containers the NVIDIA GPU on Podman before 5.4 ([#1028](https://github.com/tmac1973/llama-toolchest/issues/1028)) ([9dc6fa5](https://github.com/tmac1973/llama-toolchest/commit/9dc6fa5e9ccd29c21591bbdf862f76beb9965c3f))
* **ui:** check instance names and build tags in the browser again ([#1017](https://github.com/tmac1973/llama-toolchest/issues/1017)) ([2723678](https://github.com/tmac1973/llama-toolchest/commit/2723678224e87c0114181c7bd0d4c384ee79eb01))
* **ui:** stop cards being cut off when the page scrolls ([#1008](https://github.com/tmac1973/llama-toolchest/issues/1008)) ([2a70ef6](https://github.com/tmac1973/llama-toolchest/commit/2a70ef68f0a485d0875a709f2bbf84daa47c194a))

## [2.79.0](https://github.com/tmac1973/llama-toolchest/compare/v2.78.0...v2.79.0) (2026-12-24)


### Features

* **radiance:** add Radiance Model Converter tab, wizard, calibration/KLD, HF publish, and instance rename ([#1004](https://github.com/tmac1973/llama-toolchest/issues/1004)) ([0a64310](https://github.com/tmac1973/llama-toolchest/commit/0a6431018d0e250b496c177775bea1dbb56b42ee))


### Bug Fixes

* **radiance:** stop suggesting a lower and lower context ([#1003](https://github.com/tmac1973/llama-toolchest/issues/1003)) ([824e1e0](https://github.com/tmac1973/llama-toolchest/commit/824e1e00a3f74410708450143499974afbd3d21e))
* **ui:** remove the slow-chat banner from the Server page ([#1001](https://github.com/tmac1973/llama-toolchest/issues/1001)) ([2a005b8](https://github.com/tmac1973/llama-toolchest/commit/2a005b833fb7db126336d408a3a4b74b122d5997))

## [2.78.0](https://github.com/tmac1973/llama-toolchest/compare/v2.77.0...v2.78.0) (2026-12-22)


### Features

* **models:** curated decision model downloads ([#983](https://github.com/tmac1973/llama-toolchest/issues/983)) ([#984](https://github.com/tmac1973/llama-toolchest/issues/984)) ([0b3a154](https://github.com/tmac1973/llama-toolchest/commit/0b3a15485d9d0a6a95baa7059d2f34c70fa41657))
* **models:** measured VRAM on decision cards, 2048 micro-batch for one-batch decision models ([#983](https://github.com/tmac1973/llama-toolchest/issues/983)) ([#985](https://github.com/tmac1973/llama-toolchest/issues/985)) ([2e698a7](https://github.com/tmac1973/llama-toolchest/commit/2e698a7b3cfa2926f2fffb7e08794d85f9ca01eb))
* **models:** resume interrupted downloads after a restart ([#987](https://github.com/tmac1973/llama-toolchest/issues/987)) ([#990](https://github.com/tmac1973/llama-toolchest/issues/990)) ([ab8b142](https://github.com/tmac1973/llama-toolchest/commit/ab8b1428c0359ae16374ea02d898e2c80c638c77))


### Bug Fixes

* **downloads:** one download per split set, keep a restarted download ([#988](https://github.com/tmac1973/llama-toolchest/issues/988)) ([c4d328d](https://github.com/tmac1973/llama-toolchest/commit/c4d328d9e6bf423fd2d05194e9f7c2444e33926b))
* **models:** balance a layer split whose even share overloads one card ([#993](https://github.com/tmac1973/llama-toolchest/issues/993)) ([7b6fd39](https://github.com/tmac1973/llama-toolchest/commit/7b6fd3977c223c1b07a38cf9ceeb9aa9192041e4))
* **models:** decision models with an audio projector have the audio capability ([#986](https://github.com/tmac1973/llama-toolchest/issues/986)) ([af324bc](https://github.com/tmac1973/llama-toolchest/commit/af324bce5806872ae340b3525621f93052d8fba0))
* **models:** find hybrid layers from per-layer head counts ([#989](https://github.com/tmac1973/llama-toolchest/issues/989)) ([6ee4cf0](https://github.com/tmac1973/llama-toolchest/commit/6ee4cf092bbd284bf27b5f18fad640c6fba207ce))
* **models:** size a quantized cache's f16 copy by a full-attention layer ([#992](https://github.com/tmac1973/llama-toolchest/issues/992)) ([ae7fe94](https://github.com/tmac1973/llama-toolchest/commit/ae7fe94659902a76e381e582856ef337d8418829))
* **models:** size NemoChonk's indexer and MTP context from measured loads ([#991](https://github.com/tmac1973/llama-toolchest/issues/991)) ([99795cd](https://github.com/tmac1973/llama-toolchest/commit/99795cd954d2702867e190d68174667f27d14887))
* **models:** size wide dense models' activations, Gemma 4's cache copy and DFlash's cache ([#994](https://github.com/tmac1973/llama-toolchest/issues/994)) ([db66bbf](https://github.com/tmac1973/llama-toolchest/commit/db66bbff7c9e3e2bcd86e14264adda5394317cbf))
* **radiance:** a cold model's context no longer turns its vision off ([#980](https://github.com/tmac1973/llama-toolchest/issues/980)) ([4fbd34a](https://github.com/tmac1973/llama-toolchest/commit/4fbd34af9c3de154e3ce64922982a3ef6f86f05a))
* **radiance:** keep a cold model's vision across restarts ([#979](https://github.com/tmac1973/llama-toolchest/issues/979)) ([ab7ff2b](https://github.com/tmac1973/llama-toolchest/commit/ab7ff2b6ce0fd1c5bf86a90873f25f8bd9fd6258))
* **radiance:** report a model's reasoning levels to clients ([#982](https://github.com/tmac1973/llama-toolchest/issues/982)) ([011ad10](https://github.com/tmac1973/llama-toolchest/commit/011ad101e8bbaf8da3df07a5d9dc70a3ed2f7578))
* **radiance:** show a changed model's new context after a save ([#977](https://github.com/tmac1973/llama-toolchest/issues/977)) ([3d5cb5d](https://github.com/tmac1973/llama-toolchest/commit/3d5cb5d937b0872556e776a2d3d01155471c7509))
* stage 1 of the 2026-12-21 audit fixes (security and logging) ([#995](https://github.com/tmac1973/llama-toolchest/issues/995)) ([3a732ea](https://github.com/tmac1973/llama-toolchest/commit/3a732ea88ff2d3ed477d0f1c0cc874b096f9374c))


### Refactors

* **api:** stage 4 of the 2026-12-21 audit fixes (presets, sound and errors) ([#998](https://github.com/tmac1973/llama-toolchest/issues/998)) ([0b30f42](https://github.com/tmac1973/llama-toolchest/commit/0b30f4231caf6ef6106f54a6adaaec0bb08ed0a9))
* **models:** stage 2 of the 2026-12-21 audit fixes (shared constants and caches) ([#996](https://github.com/tmac1973/llama-toolchest/issues/996)) ([37db183](https://github.com/tmac1973/llama-toolchest/commit/37db183e1df8bbfb74a0ca91d3478286a6bc9b2f))
* stage 3 of the 2026-12-21 audit fixes (shared helpers and config) ([#997](https://github.com/tmac1973/llama-toolchest/issues/997)) ([52ad042](https://github.com/tmac1973/llama-toolchest/commit/52ad042542d52249f7923e5104f713ddd1a48bcf))
* **web:** stage 5 of the 2026-12-21 audit fixes (Benchmarks and Visualize scripts) ([#999](https://github.com/tmac1973/llama-toolchest/issues/999)) ([268e6b5](https://github.com/tmac1973/llama-toolchest/commit/268e6b5ba4abaa00d7dd4e78233e2ce35427cea7))

## [2.77.0](https://github.com/tmac1973/llama-toolchest/compare/v2.76.0...v2.77.0) (2026-12-19)


### Features

* **api:** report uploads, score and song length for music models ([#969](https://github.com/tmac1973/llama-toolchest/issues/969)) ([#971](https://github.com/tmac1973/llama-toolchest/issues/971)) ([148d430](https://github.com/tmac1973/llama-toolchest/commit/148d430aa5f4d722ff2747cc6e77428ef5306147))
* **radiance:** per-instance environment variables ([#974](https://github.com/tmac1973/llama-toolchest/issues/974)) ([#976](https://github.com/tmac1973/llama-toolchest/issues/976)) ([bd2bd6b](https://github.com/tmac1973/llama-toolchest/commit/bd2bd6b0cd8bb2f62cd6e240d1c37048d05ef31f))


### Bug Fixes

* **forks:** find Avalon's HRX hook in the library next to llama-server ([#970](https://github.com/tmac1973/llama-toolchest/issues/970)) ([dfd104e](https://github.com/tmac1973/llama-toolchest/commit/dfd104e614e44ad1f4898019e2ee5e31dc332f09))
* **forks:** name ROCm GPUs by their unique id ([#972](https://github.com/tmac1973/llama-toolchest/issues/972)) ([fb09ae1](https://github.com/tmac1973/llama-toolchest/commit/fb09ae120bd87b1cb97077c70242e68f6f7a0e46))
* **radiance:** report the context a short cache holds, and stop the shrinking loop ([#975](https://github.com/tmac1973/llama-toolchest/issues/975)) ([cfb0afe](https://github.com/tmac1973/llama-toolchest/commit/cfb0afe7c67b306f3b3b83c61bd1d332cfedb6cf))

## [2.76.0](https://github.com/tmac1973/llama-toolchest/compare/v2.75.0...v2.76.0) (2026-12-19)


### Features

* **builder:** build audio.cpp for sound effects ([#955](https://github.com/tmac1973/llama-toolchest/issues/955)) ([#959](https://github.com/tmac1973/llama-toolchest/issues/959)) ([ddbd7cf](https://github.com/tmac1973/llama-toolchest/commit/ddbd7cf7770ccb7c773e4ebf163564c58d5a1797))
* **forks:** download Avalon's HRX runtime and offer it on an instance ([#956](https://github.com/tmac1973/llama-toolchest/issues/956)) ([e09299e](https://github.com/tmac1973/llama-toolchest/commit/e09299e35e50c7dadd0622361c78869d684daa6f))
* **generation:** sound-effect jobs at /v1/sound/jobs ([#955](https://github.com/tmac1973/llama-toolchest/issues/955)) ([#963](https://github.com/tmac1973/llama-toolchest/issues/963)) ([ffbc48a](https://github.com/tmac1973/llama-toolchest/commit/ffbc48a907e227499392e7b24ebc9cb060f1c43a))
* **generation:** sound-effect sets for audio.cpp ([#955](https://github.com/tmac1973/llama-toolchest/issues/955)) ([#960](https://github.com/tmac1973/llama-toolchest/issues/960)) ([a08f197](https://github.com/tmac1973/llama-toolchest/commit/a08f197512e7536e7fa4080a42c8fb203435706b))
* **generation:** start and measure audio.cpp instances ([#955](https://github.com/tmac1973/llama-toolchest/issues/955)) ([#962](https://github.com/tmac1973/llama-toolchest/issues/962)) ([fc84043](https://github.com/tmac1973/llama-toolchest/commit/fc84043b1ac5296d8725f098c290bad9f6350a3e))
* **generation:** Try it dialog for sound-effect instances ([#955](https://github.com/tmac1973/llama-toolchest/issues/955)) ([#964](https://github.com/tmac1973/llama-toolchest/issues/964)) ([9aabc36](https://github.com/tmac1973/llama-toolchest/commit/9aabc36d36c2ec10e1eb25c49506e3d96ae99c6b))
* **ui:** Add instance button on the Server page Generation tab ([#968](https://github.com/tmac1973/llama-toolchest/issues/968)) ([72bec66](https://github.com/tmac1973/llama-toolchest/commit/72bec6655f7d2ef001af9f4f7b634e8c9021d378))


### Bug Fixes

* **generation:** measure fast sound sets when the GPU hides process memory ([#955](https://github.com/tmac1973/llama-toolchest/issues/955)) ([#965](https://github.com/tmac1973/llama-toolchest/issues/965)) ([486567f](https://github.com/tmac1973/llama-toolchest/commit/486567f9c78f99e600c3d5799f86d7169afecc17))
* **generation:** use the new size of the Qwen-Image-Edit 2511 Q4 file ([#961](https://github.com/tmac1973/llama-toolchest/issues/961)) ([ff2bc50](https://github.com/tmac1973/llama-toolchest/commit/ff2bc507ac044f91188b2cf104c1f53949d1e6df))

## [2.75.0](https://github.com/tmac1973/llama-toolchest/compare/v2.74.1...v2.75.0) (2026-12-18)


### Features

* **acemusic:** ROCm container image for the ACE Music service ([#923](https://github.com/tmac1973/llama-toolchest/issues/923)) ([a7d80cb](https://github.com/tmac1973/llama-toolchest/commit/a7d80cb667a3adb62b84c30fac903207a26be737))
* **forks:** a Remove refusals switch for llamAmpere instances ([#946](https://github.com/tmac1973/llama-toolchest/issues/946)) ([#947](https://github.com/tmac1973/llama-toolchest/issues/947)) ([71a08db](https://github.com/tmac1973/llama-toolchest/commit/71a08db014490de2b0abc421e4dd3827353123e2))
* **forks:** add llamAmpere's Qwen3.8 27B AI5, Inkling 4.4 bpw and Swift Inkling sets ([#935](https://github.com/tmac1973/llama-toolchest/issues/935)) ([#936](https://github.com/tmac1973/llama-toolchest/issues/936)) ([0a54f1a](https://github.com/tmac1973/llama-toolchest/commit/0a54f1a14942037b70ef3938580a350060b313de))
* **forks:** add llamAmpere's Qwen4-35B-A3B sets with a shared --ple table ([#930](https://github.com/tmac1973/llama-toolchest/issues/930)) ([#933](https://github.com/tmac1973/llama-toolchest/issues/933)) ([142411b](https://github.com/tmac1973/llama-toolchest/commit/142411ba2296503258853b274cdfed7c71237e9c))
* **forks:** add llamAmpere's standard Swift Qwen4-35B-A3B set ([#938](https://github.com/tmac1973/llama-toolchest/issues/938)) ([#939](https://github.com/tmac1973/llama-toolchest/issues/939)) ([8a36a19](https://github.com/tmac1973/llama-toolchest/commit/8a36a19d16266143fb9bd7a16b96d4e0886de36c))
* **generation:** ACE Music v1 Flash set and instance kind ([#932](https://github.com/tmac1973/llama-toolchest/issues/932)) ([a6e8100](https://github.com/tmac1973/llama-toolchest/commit/a6e8100feffa91faab9fd6205301d101b11f4a1d)), refs [#906](https://github.com/tmac1973/llama-toolchest/issues/906)
* **generation:** keep ACE Music scores and make covers from a score ([#945](https://github.com/tmac1973/llama-toolchest/issues/945)) ([3b26e15](https://github.com/tmac1973/llama-toolchest/commit/3b26e152099a429e68d3f09881d7439acac7cb4c))
* **generation:** let the ACE-Step routes reach ACE Music ([#951](https://github.com/tmac1973/llama-toolchest/issues/951)) ([94779be](https://github.com/tmac1973/llama-toolchest/commit/94779be8c17c6ab0839fb3bbeb97dec3717e81cf))
* **generation:** retake ACE Music songs from a point ([#948](https://github.com/tmac1973/llama-toolchest/issues/948)) ([6862bb7](https://github.com/tmac1973/llama-toolchest/commit/6862bb786c26ab5bb9ddc81146286f44a40d8662))
* **generation:** run ACE Music on NVIDIA GPUs ([#954](https://github.com/tmac1973/llama-toolchest/issues/954)) ([731ce9b](https://github.com/tmac1973/llama-toolchest/commit/731ce9bbb344b5caf83a207cfc3d4335307ecaf3))
* **generation:** run music jobs and Measure on ACE Music instances ([#937](https://github.com/tmac1973/llama-toolchest/issues/937)) ([94b8aaf](https://github.com/tmac1973/llama-toolchest/commit/94b8aafb9da1b9f8585566ec4bda5d9c7244d9ea)), refs [#906](https://github.com/tmac1973/llama-toolchest/issues/906)
* **generation:** start ACE Music instances as containers ([#934](https://github.com/tmac1973/llama-toolchest/issues/934)) ([c1470fd](https://github.com/tmac1973/llama-toolchest/commit/c1470fdfa332d0dea4ed519afe9d597e2411759d)), refs [#906](https://github.com/tmac1973/llama-toolchest/issues/906)
* **process:** run an instance as a container behind the Runner interface ([#929](https://github.com/tmac1973/llama-toolchest/issues/929)) ([69fe0c0](https://github.com/tmac1973/llama-toolchest/commit/69fe0c012d6423696c10609f87b11522deb01d4d))
* **radiance:** clearer model buttons, load from the card, fleet state fix ([#909](https://github.com/tmac1973/llama-toolchest/issues/909)) ([9e13cbd](https://github.com/tmac1973/llama-toolchest/commit/9e13cbdbb55dca5134eedf8f3952d231f0d6ab7a))
* **radiance:** download the files a model's serve settings name ([#911](https://github.com/tmac1973/llama-toolchest/issues/911)) ([5ba65ec](https://github.com/tmac1973/llama-toolchest/commit/5ba65ecfaa5799668c67acdea2d34ade46db1ea6))
* **radiance:** Update button for downloaded Radiance models ([#910](https://github.com/tmac1973/llama-toolchest/issues/910)) ([6e3d1b1](https://github.com/tmac1973/llama-toolchest/commit/6e3d1b1b3f373d983e3d0bb8cf083b07d00557e6))
* recognize decision models served on /v1/systemone ([#916](https://github.com/tmac1973/llama-toolchest/issues/916)) ([#925](https://github.com/tmac1973/llama-toolchest/issues/925)) ([17c69cd](https://github.com/tmac1973/llama-toolchest/commit/17c69cd4cde6ee30b50ce4d5725b5ab4d0ce61a3))
* **router:** wait for the model's process to exit on unload ([#917](https://github.com/tmac1973/llama-toolchest/issues/917)) ([#926](https://github.com/tmac1973/llama-toolchest/issues/926)) ([0bae4b4](https://github.com/tmac1973/llama-toolchest/commit/0bae4b4ce0e685cad85bcb8c9bf80e74d9c544e7))
* **speech:** add a Reverb-TTS speech card ([#915](https://github.com/tmac1973/llama-toolchest/issues/915)) ([#924](https://github.com/tmac1973/llama-toolchest/issues/924)) ([9e8db55](https://github.com/tmac1973/llama-toolchest/commit/9e8db554550c76c803aa9c92f6c124bed4773b38))
* **vision:** image token limit setting for llama.cpp's default image cap ([#919](https://github.com/tmac1973/llama-toolchest/issues/919)) ([#928](https://github.com/tmac1973/llama-toolchest/issues/928)) ([c632c50](https://github.com/tmac1973/llama-toolchest/commit/c632c500296bda6ed6396917b91543ce6b7bd18a))


### Bug Fixes

* **builds:** let llamAmpere build one of its release tags ([#943](https://github.com/tmac1973/llama-toolchest/issues/943)) ([83bea99](https://github.com/tmac1973/llama-toolchest/commit/83bea9948b979433c5464c6f1b765405cd7d1919))
* **generation:** make ACE Music songs over 3 minutes and measure a long song ([#944](https://github.com/tmac1973/llama-toolchest/issues/944)) ([949b40c](https://github.com/tmac1973/llama-toolchest/commit/949b40c060b615a7025cf1f06ab86e2596c5016d))
* **models:** label PTQ1_0 files right, and count their weights on the CPU ([#927](https://github.com/tmac1973/llama-toolchest/issues/927)) ([0295726](https://github.com/tmac1973/llama-toolchest/commit/029572656f94f03b934a7941c09f2a5dc6f0fc1c))
* **models:** run PTQ1_0 models on one GPU ([#931](https://github.com/tmac1973/llama-toolchest/issues/931)) ([fcf58bb](https://github.com/tmac1973/llama-toolchest/commit/fcf58bb584cc20e30e93238d6da1f1058fd0c5eb))
* **radiance:** show no peer-to-peer only when Radiance says so ([#912](https://github.com/tmac1973/llama-toolchest/issues/912)) ([e09c67d](https://github.com/tmac1973/llama-toolchest/commit/e09c67dc4768972c9db81a5a06f98ce30af56f2d))
* **settings:** say generation backends in the take-turns switch text ([#907](https://github.com/tmac1973/llama-toolchest/issues/907)) ([9774b9d](https://github.com/tmac1973/llama-toolchest/commit/9774b9d6bbb506cae7c21219f060ee45879f918c))
* **settings:** stop passing --ui-agent to llama.cpp b13110 and later ([#914](https://github.com/tmac1973/llama-toolchest/issues/914)) ([#922](https://github.com/tmac1973/llama-toolchest/issues/922)) ([dd032f0](https://github.com/tmac1973/llama-toolchest/commit/dd032f0c9b8890af8f05fe61abd98403e5c32dc4))
* turn off llama.cpp's draft buffer sharing, and count it right when a user turns it on ([#921](https://github.com/tmac1973/llama-toolchest/issues/921)) ([6d28ed2](https://github.com/tmac1973/llama-toolchest/commit/6d28ed29eb5d014dea5b2787ff89c207f915648a))

## [2.74.1](https://github.com/tmac1973/llama-toolchest/compare/v2.74.0...v2.74.1) (2026-12-13)


### Bug Fixes

* **video:** steady upscale progress and Opus sound in WebM videos ([#903](https://github.com/tmac1973/llama-toolchest/issues/903)) ([61e772c](https://github.com/tmac1973/llama-toolchest/commit/61e772c06e98d563ccd33ad48d9b4a91416a8bcc)), closes [#902](https://github.com/tmac1973/llama-toolchest/issues/902)

## [2.74.0](https://github.com/tmac1973/llama-toolchest/compare/v2.73.0...v2.74.0) (2026-12-12)


### Features

* **radiance:** idle stop, wake on request and a lock for whole-GPU instances ([#898](https://github.com/tmac1973/llama-toolchest/issues/898)) ([677ca0b](https://github.com/tmac1973/llama-toolchest/commit/677ca0bad1727b9c1f57728154ee05aa5b9beefa)), closes [#895](https://github.com/tmac1973/llama-toolchest/issues/895)
* **radiance:** read a model's serve settings from its model card ([#897](https://github.com/tmac1973/llama-toolchest/issues/897)) ([26f84cf](https://github.com/tmac1973/llama-toolchest/commit/26f84cf3facc40ccba71adfef0d6ba76edafda7e)), closes [#894](https://github.com/tmac1973/llama-toolchest/issues/894)
* **radiance:** stop idle Radiance and fork instances to make room ([#900](https://github.com/tmac1973/llama-toolchest/issues/900)) ([298ab63](https://github.com/tmac1973/llama-toolchest/commit/298ab63fa765d2edcde8ad2003b4b75937891753)), closes [#895](https://github.com/tmac1973/llama-toolchest/issues/895)


### Bug Fixes

* **benchmark:** check speech-only models with a speech request ([#896](https://github.com/tmac1973/llama-toolchest/issues/896)) ([bb1d78c](https://github.com/tmac1973/llama-toolchest/commit/bb1d78c86b266d93c42d0cf91edd5d2fc84ecd72))
* **images:** send masked edits to sd-server's img2img route ([#899](https://github.com/tmac1973/llama-toolchest/issues/899)) ([0b6d725](https://github.com/tmac1973/llama-toolchest/commit/0b6d725c644ce2bce81a4917b0e2c5e403639e81))
* **images:** send the picture as init_image with a masked edit ([#892](https://github.com/tmac1973/llama-toolchest/issues/892)) ([477ed55](https://github.com/tmac1973/llama-toolchest/commit/477ed551a0b994d2990adb8dc5779cb503024484)), closes [#891](https://github.com/tmac1973/llama-toolchest/issues/891)
* **radiance:** let LLM loads reach the contention stop ([#901](https://github.com/tmac1973/llama-toolchest/issues/901)) ([2cf1a7c](https://github.com/tmac1973/llama-toolchest/commit/2cf1a7c6cb3a980e95a5e95c65ee5c83cb2b4504))

## [2.73.0](https://github.com/tmac1973/llama-toolchest/compare/v2.72.1...v2.73.0) (2026-12-11)


### Features

* **forks:** launch Avalon Qwen4 with its shared MTP head ([#889](https://github.com/tmac1973/llama-toolchest/issues/889)) ([3164a3f](https://github.com/tmac1973/llama-toolchest/commit/3164a3fb940ec105337b0c55abacd2b3f39c02ed))
* **radiance:** curated models, with Qwen3.8-Flash-Next and GLM-5.3-Flash ([#888](https://github.com/tmac1973/llama-toolchest/issues/888)) ([5b33373](https://github.com/tmac1973/llama-toolchest/commit/5b33373349fbca62cedda2bb09b2176cabe7f26e))
* **server:** list text-to-speech models in Available Models and count them under llama.cpp ([#886](https://github.com/tmac1973/llama-toolchest/issues/886)) ([eac7e94](https://github.com/tmac1973/llama-toolchest/commit/eac7e94eed140cf58f7bb5ff6a4bfc48dd134dae))

## [2.72.1](https://github.com/tmac1973/llama-toolchest/compare/v2.72.0...v2.72.1) (2026-12-06)


### Bug Fixes

* **radiance:** make Radiance containers work on Podman (seccomp path, bind mounts) ([#884](https://github.com/tmac1973/llama-toolchest/issues/884)) ([29acddb](https://github.com/tmac1973/llama-toolchest/commit/29acddb7dd235520545d97621e9c85ad7fe912f5))

## [2.72.0](https://github.com/tmac1973/llama-toolchest/compare/v2.71.0...v2.72.0) (2026-12-06)


### Features

* **autoconfig:** add an Extra long (512K) context target ([#825](https://github.com/tmac1973/llama-toolchest/issues/825)) ([#826](https://github.com/tmac1973/llama-toolchest/issues/826)) ([c8e5ce8](https://github.com/tmac1973/llama-toolchest/commit/c8e5ce870548c1998a3c679916b687406a3b1c91))
* **autoconfig:** option to keep the whole model on the GPU ([#822](https://github.com/tmac1973/llama-toolchest/issues/822)) ([#823](https://github.com/tmac1973/llama-toolchest/issues/823)) ([554d174](https://github.com/tmac1973/llama-toolchest/commit/554d1746dd7d7dbf8c1f86fe2d1170814e2ad69c))
* **autoconfig:** say what one GPU holds when a plan splits a model ([#870](https://github.com/tmac1973/llama-toolchest/issues/870)) ([68a57fc](https://github.com/tmac1973/llama-toolchest/commit/68a57fc06c6e9a29aadd09bb2f8bab2298787715)), closes [#865](https://github.com/tmac1973/llama-toolchest/issues/865)
* **autotune:** try MTP draft lengths 1-3 and default MTP to 2 drafts ([#868](https://github.com/tmac1973/llama-toolchest/issues/868)) ([9d1a3ac](https://github.com/tmac1973/llama-toolchest/commit/9d1a3ac1fd1fd341c07e253a7fc8e788a3c90ff9)), closes [#864](https://github.com/tmac1973/llama-toolchest/issues/864)
* **benchmark:** benchmarks for fork and Radiance models ([#839](https://github.com/tmac1973/llama-toolchest/issues/839)) ([40219f1](https://github.com/tmac1973/llama-toolchest/commit/40219f1a6fe9c601168aacafabe00e853556483c))
* **benchmarks:** run Quick Benchmark on fork and Radiance models ([#874](https://github.com/tmac1973/llama-toolchest/issues/874)) ([85d7575](https://github.com/tmac1973/llama-toolchest/commit/85d7575da75dd3ed5e4d76e0f20036a995998c9f))
* **engine-notes:** show each engine's notes on its own tab ([#841](https://github.com/tmac1973/llama-toolchest/issues/841)) ([5a59eb2](https://github.com/tmac1973/llama-toolchest/commit/5a59eb24e1f53642fce3eb6a7f75e276172f00dc))
* **forks:** add Avalon's Qwen4-35B-A3B download ([#873](https://github.com/tmac1973/llama-toolchest/issues/873)) ([c8218d2](https://github.com/tmac1973/llama-toolchest/commit/c8218d2516afe4be92cc5f0d59a83d5ba8324dd8))
* **forks:** add llamAmpere's small-card and looped model sets ([#881](https://github.com/tmac1973/llama-toolchest/issues/881)) ([46d16a8](https://github.com/tmac1973/llama-toolchest/commit/46d16a81583ee6d5ccb9876324fa5a1120fa7a6f))
* **forks:** download fork model sets on Download Models ([#879](https://github.com/tmac1973/llama-toolchest/issues/879)) ([12549cd](https://github.com/tmac1973/llama-toolchest/commit/12549cdbba2ffd2d25c4a4b8d2e269247b3fb54d))
* **forks:** llamAmpere, with model sets, card presets and any chat model ([#833](https://github.com/tmac1973/llama-toolchest/issues/833)) ([bc2bb43](https://github.com/tmac1973/llama-toolchest/commit/bc2bb430b38db08c9d18ef5b6ffd8571e039c2fd))
* **forks:** switch each fork on or off on its own ([#876](https://github.com/tmac1973/llama-toolchest/issues/876)) ([b36e3da](https://github.com/tmac1973/llama-toolchest/commit/b36e3daf1b704707452b681c9f69acb41e8ca658))
* **live-perf:** add generation jobs to Live Performance as seconds per output ([#837](https://github.com/tmac1973/llama-toolchest/issues/837)) ([33d4b7b](https://github.com/tmac1973/llama-toolchest/commit/33d4b7b871dca3107fc1b735fd1ff8b3ba48a508))
* **live-perf:** label each Live Performance row with its engine ([#836](https://github.com/tmac1973/llama-toolchest/issues/836)) ([284822a](https://github.com/tmac1973/llama-toolchest/commit/284822a14966a790319ce8db8a75f73122344963))
* **models:** one tab per engine on the Models page ([#843](https://github.com/tmac1973/llama-toolchest/issues/843)) ([4110c13](https://github.com/tmac1973/llama-toolchest/commit/4110c13ae2b41ab491cf8c8ce4c3fe8483c72c98))
* **radiance:** filter the model search by tp and rename the tab to Models ([#883](https://github.com/tmac1973/llama-toolchest/issues/883)) ([99fbb6e](https://github.com/tmac1973/llama-toolchest/commit/99fbb6ea0ef9a6be246616086ab5ff857ca2f531))
* **radiance:** Qwen4-35B-A3B starter and Hugging Face community model search ([#829](https://github.com/tmac1973/llama-toolchest/issues/829)) ([cc2642c](https://github.com/tmac1973/llama-toolchest/commit/cc2642c5ab33344ee2f9d0d0c40ef87a27932ae8))
* **radiance:** Update button for a newer image and copy buttons for model names ([#830](https://github.com/tmac1973/llama-toolchest/issues/830)) ([c5fe8e6](https://github.com/tmac1973/llama-toolchest/commit/c5fe8e6b847b9b89b7131e27f2e52e52821e6a48))
* **server:** action menus and inline logs for engine instances ([#842](https://github.com/tmac1973/llama-toolchest/issues/842)) ([e11b5b5](https://github.com/tmac1973/llama-toolchest/commit/e11b5b50797876118b2382466e4079c78b3b6abc))
* **server:** Engines card and Available Models for every engine ([#838](https://github.com/tmac1973/llama-toolchest/issues/838)) ([235c4b3](https://github.com/tmac1973/llama-toolchest/commit/235c4b3809189fb8324f6057a99437be52302ba6))
* **server:** one tab per engine on the Server page ([#840](https://github.com/tmac1973/llama-toolchest/issues/840)) ([2ba2ca3](https://github.com/tmac1973/llama-toolchest/commit/2ba2ca38b6984fb50c544f4efac41def65845411))
* **settings:** one tab per group of settings, and a search box ([#848](https://github.com/tmac1973/llama-toolchest/issues/848)) ([8260a06](https://github.com/tmac1973/llama-toolchest/commit/8260a0696ffdd8428e83fe7db450c508226fc2e1))
* **ui:** engine badges on the Download Models tabs ([#852](https://github.com/tmac1973/llama-toolchest/issues/852)) ([73dcb73](https://github.com/tmac1973/llama-toolchest/commit/73dcb732194d0b048ac6a80e3c6dc9852a52d148))
* **ui:** GGUF search gets its own tab on Download Models ([#851](https://github.com/tmac1973/llama-toolchest/issues/851)) ([c9b3ace](https://github.com/tmac1973/llama-toolchest/commit/c9b3aceb17d57ab146c46c6e8e0d2204f0a1b345))
* **ui:** phone launcher with status and full-screen sections ([#853](https://github.com/tmac1973/llama-toolchest/issues/853)) ([2757abf](https://github.com/tmac1973/llama-toolchest/commit/2757abfe10ab87fdc531e748c1bc50c2415fda61))


### Bug Fixes

* **autoconfig:** cap each GPU's generation reservation at the card's size ([#875](https://github.com/tmac1973/llama-toolchest/issues/875)) ([55ecbc9](https://github.com/tmac1973/llama-toolchest/commit/55ecbc9cef10057aaf9ecf9cce4656016fde7c77))
* **autoconfig:** other-programs note offers less offload only when the plan has some ([#827](https://github.com/tmac1973/llama-toolchest/issues/827)) ([c608439](https://github.com/tmac1973/llama-toolchest/commit/c608439b91cf3fc886892ec480a10c27d035b025))
* **autotune:** tune the profile's own speculative setting when it wins ([#871](https://github.com/tmac1973/llama-toolchest/issues/871)) ([b0ac70f](https://github.com/tmac1973/llama-toolchest/commit/b0ac70fb01af22d2b64221bd08f5415d4ea2b20b))
* **download:** tabs on Download Models, and recommendations for the whole GPUs ([#846](https://github.com/tmac1973/llama-toolchest/issues/846)) ([a2af8ee](https://github.com/tmac1973/llama-toolchest/commit/a2af8ee9931f71162aa967b0d773752fffbbb917))
* forkRunningBuild searched builder.List(), which holds llama.cpp ([6bdaa22](https://github.com/tmac1973/llama-toolchest/commit/6bdaa22fb77508ec62355f5c554a2e41c82d6402))
* **generation:** check for ffmpeg before a WebM video with sound ([#877](https://github.com/tmac1973/llama-toolchest/issues/877)) ([73bd7b2](https://github.com/tmac1973/llama-toolchest/commit/73bd7b2e05282b827ed29fbf74a2fb590a5e0f7a)), closes [#872](https://github.com/tmac1973/llama-toolchest/issues/872)
* **radiance:** report parallel requests and vision for Radiance models ([#849](https://github.com/tmac1973/llama-toolchest/issues/849)) ([591e4fd](https://github.com/tmac1973/llama-toolchest/commit/591e4fd7a2e762b3e73d83cdf268d4b30cedc0d0))
* **security:** keep stored secrets to their own host and out of view ([#855](https://github.com/tmac1973/llama-toolchest/issues/855)) ([22d325c](https://github.com/tmac1973/llama-toolchest/commit/22d325c0e54c85fb63dbfd33f945129259e93b9c))
* **server:** public model names in Live Performance and no stale tab hash ([#845](https://github.com/tmac1973/llama-toolchest/issues/845)) ([2755cfd](https://github.com/tmac1973/llama-toolchest/commit/2755cfd7da56f9b897ce76fd9eaaf05154c89c0f))
* **sidebar:** show running Radiance and fork instances on the GPU map ([#882](https://github.com/tmac1973/llama-toolchest/issues/882)) ([7d9c699](https://github.com/tmac1973/llama-toolchest/commit/7d9c6990731c5d822789656f40407f7c7846e5b1))
* **ui:** build options wrap instead of running out of the card ([#854](https://github.com/tmac1973/llama-toolchest/issues/854)) ([64fccfb](https://github.com/tmac1973/llama-toolchest/commit/64fccfbd75b930b05c54cdcf3ee672cdfef11af0))
* **ui:** full-width, non-overlapping sidebar links ([#847](https://github.com/tmac1973/llama-toolchest/issues/847)) ([9976320](https://github.com/tmac1973/llama-toolchest/commit/99763205e16bb926ee0e6205068b6245446e0454))
* **ui:** readable text in the instance ⋯ menu ([#850](https://github.com/tmac1973/llama-toolchest/issues/850)) ([9b3f29c](https://github.com/tmac1973/llama-toolchest/commit/9b3f29cbc920cb8083154c5212b077adae384859))
* **ui:** warn when a model's plan is over a GPU's budget, and explain out-of-memory errors ([#869](https://github.com/tmac1973/llama-toolchest/issues/869)) ([7f35384](https://github.com/tmac1973/llama-toolchest/commit/7f353846e3059776e04924681ebe203efd199285)), closes [#866](https://github.com/tmac1973/llama-toolchest/issues/866)
* **vram:** count Inkling 2's relative attention at what b12801+ uses ([#880](https://github.com/tmac1973/llama-toolchest/issues/880)) ([df7b465](https://github.com/tmac1973/llama-toolchest/commit/df7b465281f1a43cf02777a0e4988967b87d2618))
* **vram:** count ROCm runtime memory for sparse attention and MTP drafting ([#878](https://github.com/tmac1973/llama-toolchest/issues/878)) ([3b5f9b2](https://github.com/tmac1973/llama-toolchest/commit/3b5f9b29d9e9549d1228e0635fffd33624a8d369))


### Refactors

* stage 2 of the 2026-12-05 audit fixes (shared helpers) ([#860](https://github.com/tmac1973/llama-toolchest/issues/860)) ([a9d2045](https://github.com/tmac1973/llama-toolchest/commit/a9d2045674a52438e87c7289464982f03795e8dd))
* stage 3 of the 2026-12-05 audit fixes (engine model sets) ([#861](https://github.com/tmac1973/llama-toolchest/issues/861)) ([5060cc6](https://github.com/tmac1973/llama-toolchest/commit/5060cc6ccac71df7c2e7049baaeb58ac50f97f54))
* stage 4 of the 2026-12-05 audit fixes (benchmark instance cells) ([#862](https://github.com/tmac1973/llama-toolchest/issues/862)) ([6bdaa22](https://github.com/tmac1973/llama-toolchest/commit/6bdaa22fb77508ec62355f5c554a2e41c82d6402))
* stage 5 of the 2026-12-05 audit fixes (front end) ([#863](https://github.com/tmac1973/llama-toolchest/issues/863)) ([8a6f7c3](https://github.com/tmac1973/llama-toolchest/commit/8a6f7c3a9fc20c78adfacbd5cb7549181d1fbbc8))

## [2.71.0](https://github.com/tmac1973/llama-toolchest/compare/v2.70.1...v2.71.0) (2026-12-04)


### Features

* **models:** upload model files from the browser, and document adding your own models ([#815](https://github.com/tmac1973/llama-toolchest/issues/815)) ([11cb0af](https://github.com/tmac1973/llama-toolchest/commit/11cb0af81e0d226bd0f60358afaf9eb1ea894a4d))


### Bug Fixes

* **generation:** keep a gen instance's measurement when it moves to an identical GPU ([#819](https://github.com/tmac1973/llama-toolchest/issues/819)) ([e5b0e21](https://github.com/tmac1973/llama-toolchest/commit/e5b0e21749952ce16da0e811cc0f6bca79347477))
* **vram:** measure the ROCm layer split and the fused sparse-attention indexer ([#820](https://github.com/tmac1973/llama-toolchest/issues/820)) ([916eebd](https://github.com/tmac1973/llama-toolchest/commit/916eebd82b7a8cd823b94abaaf9b46a830a5424d))
* **vram:** put a hybrid's KV cache on its attention layers in the layer split ([#821](https://github.com/tmac1973/llama-toolchest/issues/821)) ([a6a2fb5](https://github.com/tmac1973/llama-toolchest/commit/a6a2fb53be8ce2fc9e51b5981223d07713819414))

## [2.70.1](https://github.com/tmac1973/llama-toolchest/compare/v2.70.0...v2.70.1) (2026-12-03)


### Bug Fixes

* **builder:** keep library soname symlinks when installing a build ([#813](https://github.com/tmac1973/llama-toolchest/issues/813)) ([161da75](https://github.com/tmac1973/llama-toolchest/commit/161da754369750defe41bdda20aa5c176b5eb1c7))

## [2.70.0](https://github.com/tmac1973/llama-toolchest/compare/v2.69.0...v2.70.0) (2026-12-01)


### Features

* **api:** advertise the continue capability for LTX-2.5 video instances ([#740](https://github.com/tmac1973/llama-toolchest/issues/740)) ([#747](https://github.com/tmac1973/llama-toolchest/issues/747)) ([a697ca2](https://github.com/tmac1973/llama-toolchest/commit/a697ca249890fa63eaa44da106bae6a02cffa336))
* **api:** hold GPUs for and route requests to Radiance instances ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#770](https://github.com/tmac1973/llama-toolchest/issues/770)) ([79c5461](https://github.com/tmac1973/llama-toolchest/commit/79c5461c8a019fbf038b8b1cc5f3c9e7c37eb5be))
* **api:** keep and continue LTX videos through the video job API ([#740](https://github.com/tmac1973/llama-toolchest/issues/740)) ([#745](https://github.com/tmac1973/llama-toolchest/issues/745)) ([36a032a](https://github.com/tmac1973/llama-toolchest/commit/36a032a9b07a5452b0d15272bed4a6d1965bf27e))
* **api:** route image, multipart, video and realtime requests to Radiance and endpoints ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#778](https://github.com/tmac1973/llama-toolchest/issues/778)) ([a901e19](https://github.com/tmac1973/llama-toolchest/commit/a901e19c986ada8ea540e2cd185c5646910e3051))
* **api:** route model names to external OpenAI-compatible endpoints ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#758](https://github.com/tmac1973/llama-toolchest/issues/758)) ([15cdbac](https://github.com/tmac1973/llama-toolchest/commit/15cdbaca915519ed45485a17a6197db2c8c05281))
* **containerapi:** add a Docker Engine API client for Docker and Podman ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#765](https://github.com/tmac1973/llama-toolchest/issues/765)) ([c74d6af](https://github.com/tmac1973/llama-toolchest/commit/c74d6af48aa05459015f0ce3dab6ed437c97cadf))
* **generation:** add the DGL template for kept and continued LTX videos ([#740](https://github.com/tmac1973/llama-toolchest/issues/740)) ([#742](https://github.com/tmac1973/llama-toolchest/issues/742)) ([f32ca5b](https://github.com/tmac1973/llama-toolchest/commit/f32ca5b2b5260c5a10eadaad3bb463a82b48d40d))
* **generation:** give continuable video instances their model folders ([#740](https://github.com/tmac1973/llama-toolchest/issues/740)) ([#743](https://github.com/tmac1973/llama-toolchest/issues/743)) ([f95164f](https://github.com/tmac1973/llama-toolchest/commit/f95164f67a15ef00cb8342049c0f4666f5e9325b))
* **models:** default voice and language for speech models ([#755](https://github.com/tmac1973/llama-toolchest/issues/755)) ([#763](https://github.com/tmac1973/llama-toolchest/issues/763)) ([60172ac](https://github.com/tmac1973/llama-toolchest/commit/60172ac6497b162e3bba7f573076db76add9c3ba))
* **models:** recognise DFlash2 draft heads ([#754](https://github.com/tmac1973/llama-toolchest/issues/754)) ([#762](https://github.com/tmac1973/llama-toolchest/issues/762)) ([b5a5d4b](https://github.com/tmac1973/llama-toolchest/commit/b5a5d4b56b9e44cfd7205a23cf0cacf3d3f583e0))
* **monitor:** read AMD GPU unique IDs ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#764](https://github.com/tmac1973/llama-toolchest/issues/764)) ([6683140](https://github.com/tmac1973/llama-toolchest/commit/6683140280fbd2a62514d37a1ed3dfbc35a78652))
* **radiance:** add the instance store, config writer and starter entries ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#768](https://github.com/tmac1973/llama-toolchest/issues/768)) ([80370eb](https://github.com/tmac1973/llama-toolchest/commit/80370eb953db536b9e230e9e29a292228f6c784f))
* **radiance:** download Radiance models and starter files ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#772](https://github.com/tmac1973/llama-toolchest/issues/772)) ([73dc2bd](https://github.com/tmac1973/llama-toolchest/commit/73dc2bd1f9b8d6a4f79be15c90c5a2599c1f2d96))
* **radiance:** enter context in K tokens and show how much fits ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#783](https://github.com/tmac1973/llama-toolchest/issues/783)) ([ac1a3ec](https://github.com/tmac1973/llama-toolchest/commit/ac1a3ec221f0aca6e9922add2fa22dbcb86addd0))
* **radiance:** read the context that fits from a failed start, and list models in the table ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#785](https://github.com/tmac1973/llama-toolchest/issues/785)) ([694cb92](https://github.com/tmac1973/llama-toolchest/commit/694cb92e411da550bf0b8da9af19a2987535e516))
* **radiance:** run Radiance instances on host installs ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#777](https://github.com/tmac1973/llama-toolchest/issues/777)) ([a0c3f2b](https://github.com/tmac1973/llama-toolchest/commit/a0c3f2b449ce364dac5a8f450bd7256c50777fde))
* **radiance:** run, stop and adopt Radiance containers ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#769](https://github.com/tmac1973/llama-toolchest/issues/769)) ([ddf5820](https://github.com/tmac1973/llama-toolchest/commit/ddf582047ec6736ffe5c993226d1530fa385c6df))
* **radiance:** unload idle router models on a Radiance instance's GPUs at start ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#776](https://github.com/tmac1973/llama-toolchest/issues/776)) ([6e7eeee](https://github.com/tmac1973/llama-toolchest/commit/6e7eeeee98b2775b4c34c30e95efd129bf3d98ce))
* **server:** manage Radiance instances on the Server page ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#771](https://github.com/tmac1973/llama-toolchest/issues/771)) ([78ff499](https://github.com/tmac1973/llama-toolchest/commit/78ff499c0bb0fca2fcf1e94a1c6d67c722c5c611))
* **settings:** add the Radiance (experimental) switch ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#761](https://github.com/tmac1973/llama-toolchest/issues/761)) ([39d2660](https://github.com/tmac1973/llama-toolchest/commit/39d2660eeed68be851a88585ed9aa090b1986c01))
* **settings:** agent mode switch for the built-in Llama Chat ([#756](https://github.com/tmac1973/llama-toolchest/issues/756)) ([#766](https://github.com/tmac1973/llama-toolchest/issues/766)) ([151b57a](https://github.com/tmac1973/llama-toolchest/commit/151b57a62ca6e27d4bbfaed3343e634f0de7cb9f))
* **setup:** offer container engine socket access for Radiance ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#767](https://github.com/tmac1973/llama-toolchest/issues/767)) ([d771324](https://github.com/tmac1973/llama-toolchest/commit/d77132465070c95c0ab3e0461092c8faf777361a))


### Bug Fixes

* **api:** refuse a fork instance name that anything else answers to ([#795](https://github.com/tmac1973/llama-toolchest/issues/795)) ([e232968](https://github.com/tmac1973/llama-toolchest/commit/e2329689232f5baeb360788acd7c18bd164f6730))
* handle form errors and wrap errors the same way everywhere ([#808](https://github.com/tmac1973/llama-toolchest/issues/808)) ([8510735](https://github.com/tmac1973/llama-toolchest/commit/8510735b680e721cfae60b0603f92923c7498b01))
* open damaged generation, fork, endpoint and Radiance stores read-only ([#799](https://github.com/tmac1973/llama-toolchest/issues/799)) ([7965f28](https://github.com/tmac1973/llama-toolchest/commit/7965f28b71888453f641f1c55f1b3fece6ac0dde))
* **radiance:** check that Radiance is up with /v1/models, not /ping ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#773](https://github.com/tmac1973/llama-toolchest/issues/773)) ([6045990](https://github.com/tmac1973/llama-toolchest/commit/6045990a160edd56746662e77fb10bad14abab7e))
* **radiance:** field test fixes: refusal wording, P2P line, model list JSON keys ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#774](https://github.com/tmac1973/llama-toolchest/issues/774)) ([4a92eed](https://github.com/tmac1973/llama-toolchest/commit/4a92eed5ccb7289a13e3b06aaf2eeeb52d574359))
* **radiance:** keep the GPU in-use note on the GPU's line ([#782](https://github.com/tmac1973/llama-toolchest/issues/782)) ([34cead5](https://github.com/tmac1973/llama-toolchest/commit/34cead5f02a4f6a72322edcf54b09465320188a8))
* **radiance:** wait for the last log lines before failing an exited instance ([#787](https://github.com/tmac1973/llama-toolchest/issues/787)) ([43e612d](https://github.com/tmac1973/llama-toolchest/commit/43e612decabf71c646d8a8a2f53e5e5942b0df93))
* **setup:** check that the engine socket answers, not only that its file exists ([#746](https://github.com/tmac1973/llama-toolchest/issues/746)) ([#779](https://github.com/tmac1973/llama-toolchest/issues/779)) ([59c2984](https://github.com/tmac1973/llama-toolchest/commit/59c298430e883ee232e5bc04c01b7c4b77683515))
* tidy the audit's logging findings ([#807](https://github.com/tmac1973/llama-toolchest/issues/807)) ([74c63be](https://github.com/tmac1973/llama-toolchest/commit/74c63be5c6415662176552bdb44380be327f6b9d))
* **vram:** count one recurrent state on builds that replay drafts ([#752](https://github.com/tmac1973/llama-toolchest/issues/752)) ([#759](https://github.com/tmac1973/llama-toolchest/issues/759)) ([fb95f66](https://github.com/tmac1973/llama-toolchest/commit/fb95f66fa6626eb1727390c1bd17867d6015e572))
* **web:** read error replies with errorMessageFrom and drop alert() ([#802](https://github.com/tmac1973/llama-toolchest/issues/802)) ([7ec9411](https://github.com/tmac1973/llama-toolchest/commit/7ec9411a825e160c929e993cd91acec560d3d50a))
* **web:** tick every section again when another backup file is chosen ([#805](https://github.com/tmac1973/llama-toolchest/issues/805)) ([a2577d5](https://github.com/tmac1973/llama-toolchest/commit/a2577d5f0dd84c6c333ab5163b42bbaa97109e92))


### Refactors

* **api:** build random IDs and tokens with one randomHex helper ([#791](https://github.com/tmac1973/llama-toolchest/issues/791)) ([c6eecc0](https://github.com/tmac1973/llama-toolchest/commit/c6eecc04827ba77eef1d208454f0e28266021954))
* **api:** check free disk space for downloads with one helper ([#792](https://github.com/tmac1973/llama-toolchest/issues/792)) ([b6f0642](https://github.com/tmac1973/llama-toolchest/commit/b6f0642f36c292f31022bfb6deb04ee8b56f082b))
* **api:** leave a Radiance instance out of the port map by its ID ([#794](https://github.com/tmac1973/llama-toolchest/issues/794)) ([ab053b8](https://github.com/tmac1973/llama-toolchest/commit/ab053b8154abea421bfa59915cab103a4a215a2d))
* **api:** one attachment header, BytesToGiB and one machine reading ([#809](https://github.com/tmac1973/llama-toolchest/issues/809)) ([3293165](https://github.com/tmac1973/llama-toolchest/commit/3293165e8aae45698cf46219d74c0c9a91d673b7))
* **api:** share the whole-GPU reservation code of fork and Radiance instances ([#789](https://github.com/tmac1973/llama-toolchest/issues/789)) ([a10b14e](https://github.com/tmac1973/llama-toolchest/commit/a10b14eb351f0d36d7afcacd3eaf310adfdbf9c4))
* build the four JSON stores on jsonstore.File and jsonstore.List ([#798](https://github.com/tmac1973/llama-toolchest/issues/798)) ([6530606](https://github.com/tmac1973/llama-toolchest/commit/65306065e96844d3b8c51a6437f1f4662a061c64))
* name the .part suffix and the fork/radiance instance keys ([#793](https://github.com/tmac1973/llama-toolchest/issues/793)) ([5a7195c](https://github.com/tmac1973/llama-toolchest/commit/5a7195c7a0aae50cc15ebfaf2bad430b8c5d47d1))
* **radiance:** send every request to an instance through Manager.Do ([#790](https://github.com/tmac1973/llama-toolchest/issues/790)) ([5528849](https://github.com/tmac1973/llama-toolchest/commit/5528849fb905bc6b5598a9c4a7f718249c9d6197))
* share the locked map, the log stream and the checkpoint scan ([#796](https://github.com/tmac1973/llama-toolchest/issues/796)) ([445cf6b](https://github.com/tmac1973/llama-toolchest/commit/445cf6b9f987a60fbac6438fc68b8b99e95d5c9f))

## [2.69.0](https://github.com/tmac1973/llama-toolchest/compare/v2.68.0...v2.69.0) (2026-11-27)


### Features

* **generation:** add a Ming-Image 0.2 Design catalog set ([#734](https://github.com/tmac1973/llama-toolchest/issues/734)) ([43ecc8f](https://github.com/tmac1973/llama-toolchest/commit/43ecc8fadf07c6f8fae32049ff9864f7587bbbe6))


### Bug Fixes

* **download:** fetch model files over HTTP/1.1 ([#735](https://github.com/tmac1973/llama-toolchest/issues/735)) ([4f9d7a7](https://github.com/tmac1973/llama-toolchest/commit/4f9d7a70a7c8027045d8dee8be964d4b1f805a16))
* **generation:** give the DGL upscale an RGB picture and keep its alpha ([#737](https://github.com/tmac1973/llama-toolchest/issues/737)) ([#738](https://github.com/tmac1973/llama-toolchest/issues/738)) ([46dd3e8](https://github.com/tmac1973/llama-toolchest/commit/46dd3e8433b2e32f72b0f98ffa3f8866249bfb2b))
* **generation:** poll DGL jobs at the poll_url from sd.cpp master-1133 ([#733](https://github.com/tmac1973/llama-toolchest/issues/733)) ([#736](https://github.com/tmac1973/llama-toolchest/issues/736)) ([f3858e5](https://github.com/tmac1973/llama-toolchest/commit/f3858e52380f527ad011395a84862e23f5df0320))
* **ui:** keep the loop-core note from covering its switch ([#731](https://github.com/tmac1973/llama-toolchest/issues/731)) ([dfb3bc7](https://github.com/tmac1973/llama-toolchest/commit/dfb3bc7fa18dacc5468fae165289775da18a77b1))

## [2.68.0](https://github.com/tmac1973/llama-toolchest/compare/v2.67.0...v2.68.0) (2026-11-26)


### Features

* **generation:** add an LTX-2.5 distilled catalog set ([#718](https://github.com/tmac1973/llama-toolchest/issues/718)) ([50a5def](https://github.com/tmac1973/llama-toolchest/commit/50a5defdef669f0d0fc3624ebac92ba53c39356a)), closes [#716](https://github.com/tmac1973/llama-toolchest/issues/716)
* **generation:** per-instance choice to run the text model on the GPU ([#720](https://github.com/tmac1973/llama-toolchest/issues/720)) ([e00d914](https://github.com/tmac1973/llama-toolchest/commit/e00d914b2055a20c1e99c2833a7c449f50bac15f)), closes [#719](https://github.com/tmac1973/llama-toolchest/issues/719)
* **generation:** Wan2.2 T2V A14B catalog sets, high-noise settings per request ([#724](https://github.com/tmac1973/llama-toolchest/issues/724)) ([d02dbab](https://github.com/tmac1973/llama-toolchest/commit/d02dbabdb5ff0c5e74d315a054e131bd92da54e1)), closes [#717](https://github.com/tmac1973/llama-toolchest/issues/717)


### Bug Fixes

* **api:** say a video upscaler Measure ran out of GPU memory once ([#713](https://github.com/tmac1973/llama-toolchest/issues/713)) ([c526b97](https://github.com/tmac1973/llama-toolchest/commit/c526b97b837b661532e62b9179a89010c67c4371))
* **generation:** adapt video upscalers to sd.cpp master-1129/1132 (OOM code, DGL cancel, --max-vram) ([#715](https://github.com/tmac1973/llama-toolchest/issues/715)) ([3f831e6](https://github.com/tmac1973/llama-toolchest/commit/3f831e61ddeb59c3160c175ae3c06b0f669b19d7))
* **generation:** leave 2 GiB of a video instance's limit free under --max-vram ([#730](https://github.com/tmac1973/llama-toolchest/issues/730)) ([eb5acae](https://github.com/tmac1973/llama-toolchest/commit/eb5acaef70a2854f0b32e5745b62794052d50730))
* **generation:** run ESRGAN upscales as a DGL script on sd.cpp builds with DGL ([#721](https://github.com/tmac1973/llama-toolchest/issues/721)) ([#722](https://github.com/tmac1973/llama-toolchest/issues/722)) ([0a98a58](https://github.com/tmac1973/llama-toolchest/commit/0a98a5875b7003ab5e7f98e16fe6cc97255a125f))

## [2.67.0](https://github.com/tmac1973/llama-toolchest/compare/v2.66.0...v2.67.0) (2026-11-25)


### Features

* **api:** video upscale jobs at /v1/videos/upscale/jobs ([#708](https://github.com/tmac1973/llama-toolchest/issues/708)) ([585fa39](https://github.com/tmac1973/llama-toolchest/commit/585fa396b451f6e5132e0b82e2bafc4ee109f969))
* **generation:** add the vupscale set kind with RelayVSR and SeedVR2 catalog sets ([#704](https://github.com/tmac1973/llama-toolchest/issues/704)) ([2872b70](https://github.com/tmac1973/llama-toolchest/commit/2872b703e3b4dec0374b0f0a0968588bce07cd3f))
* **generation:** DGL scripts and client for video upscaling ([#706](https://github.com/tmac1973/llama-toolchest/issues/706)) ([bd1970c](https://github.com/tmac1973/llama-toolchest/commit/bd1970c64cca551e747b25546c76085f475a4726))
* **generation:** measure video upscaler instances and refuse clips above the measured size ([#709](https://github.com/tmac1973/llama-toolchest/issues/709)) ([6fdb0e7](https://github.com/tmac1973/llama-toolchest/commit/6fdb0e70b76a608bcb628be2a148fe5b062cdec5))
* **generation:** read clip size and frame count for video upscaling ([#702](https://github.com/tmac1973/llama-toolchest/issues/702)) ([d0bfb45](https://github.com/tmac1973/llama-toolchest/commit/d0bfb454217821ecf5b6d36fae4f783bb5c3d189))
* **generation:** start video upscaler instances and refuse builds without DGL ([#705](https://github.com/tmac1973/llama-toolchest/issues/705)) ([8d9b4ed](https://github.com/tmac1973/llama-toolchest/commit/8d9b4ed80c49a7042202da0ae922be3401fc50da))


### Bug Fixes

* **generation:** video upscaler field test: no --max-vram, clear out-of-memory errors ([#711](https://github.com/tmac1973/llama-toolchest/issues/711)) ([5c4da5b](https://github.com/tmac1973/llama-toolchest/commit/5c4da5bda879bfa20da239ecac85e68c86ac5abb))
* **gen:** limit 720p HunyuanVideo to 69 frames and drop LTO from sd.cpp ROCm builds ([#699](https://github.com/tmac1973/llama-toolchest/issues/699)) ([8b1237c](https://github.com/tmac1973/llama-toolchest/commit/8b1237c36e219ed154f9892691516f03fa02c958))

## [2.66.0](https://github.com/tmac1973/llama-toolchest/compare/v2.65.0...v2.66.0) (2026-11-24)


### Features

* **models:** add five speech model cards and fix speech-only detection ([#696](https://github.com/tmac1973/llama-toolchest/issues/696)) ([6d2ddf1](https://github.com/tmac1973/llama-toolchest/commit/6d2ddf1854d024be0168205945603b484da2e2cc))

## [2.65.0](https://github.com/tmac1973/llama-toolchest/compare/v2.64.0...v2.65.0) (2026-11-23)


### Features

* **autoconfig:** fit the context in eighths and offer 256K, 512K and 1M ([#692](https://github.com/tmac1973/llama-toolchest/issues/692)) ([7aa4092](https://github.com/tmac1973/llama-toolchest/commit/7aa4092631c4262fa18f38f28995ad37a88984bd))
* **models:** keep a looped model's loop core on one GPU ([#693](https://github.com/tmac1973/llama-toolchest/issues/693)) ([cb62021](https://github.com/tmac1973/llama-toolchest/commit/cb62021c1bcc7591be0dda675e53f64dd6d95e89)), closes [#690](https://github.com/tmac1973/llama-toolchest/issues/690)


### Bug Fixes

* **models:** count a custom layer split by layer on the GPU map ([#691](https://github.com/tmac1973/llama-toolchest/issues/691)) ([1eb6c36](https://github.com/tmac1973/llama-toolchest/commit/1eb6c36bb4356f852b74d74b4bc4f8bc191e80c0)), closes [#690](https://github.com/tmac1973/llama-toolchest/issues/690)

## [2.64.0](https://github.com/tmac1973/llama-toolchest/compare/v2.63.0...v2.64.0) (2026-11-22)


### Features

* **models:** Qwen3-TTS speech model card and /tts request fields ([#683](https://github.com/tmac1973/llama-toolchest/issues/683)) ([186e543](https://github.com/tmac1973/llama-toolchest/commit/186e543057c872b2a693abf132d187f5ba706b53)), closes [#680](https://github.com/tmac1973/llama-toolchest/issues/680)
* **video:** Wan2.2 S2V speech-to-video set with an audio input ([#686](https://github.com/tmac1973/llama-toolchest/issues/686)) ([9567bf0](https://github.com/tmac1973/llama-toolchest/commit/9567bf0e712e29baa50e746ac3053a8af8eb5007))


### Bug Fixes

* **generation:** leave out high-noise flags that sd.cpp master-1116 removed ([#687](https://github.com/tmac1973/llama-toolchest/issues/687)) ([e7378d5](https://github.com/tmac1973/llama-toolchest/commit/e7378d53bb573ec43413bf3f518a3adac2d7afd4))
* **generation:** run sd-server without ggml's GPU buffer cache ([#688](https://github.com/tmac1973/llama-toolchest/issues/688)) ([72d5cc3](https://github.com/tmac1973/llama-toolchest/commit/72d5cc35e9eb7c5a9a977286a39e1191c9be69e9))

## [2.63.0](https://github.com/tmac1973/llama-toolchest/compare/v2.62.0...v2.63.0) (2026-11-22)


### Features

* **builder:** build stable-diffusion.cpp and acestep.cpp with Metal on macOS ([#664](https://github.com/tmac1973/llama-toolchest/issues/664)) ([66404e8](https://github.com/tmac1973/llama-toolchest/commit/66404e87c260ac8b0f31df5e02eb578c3cda0541))
* **builder:** keep stable-diffusion.cpp recipe files with each build ([#654](https://github.com/tmac1973/llama-toolchest/issues/654)) ([5b70de0](https://github.com/tmac1973/llama-toolchest/commit/5b70de021ac4fd921d4d1a1a1a6d17b8e0bdcaa0))
* **generation:** browse Hugging Face files in the custom set form ([#670](https://github.com/tmac1973/llama-toolchest/issues/670)) ([2b85cc8](https://github.com/tmac1973/llama-toolchest/commit/2b85cc8d1af87c0957d498ec9ccd0010c587fe35))
* **generation:** download Hugging Face files for custom sets ([#669](https://github.com/tmac1973/llama-toolchest/issues/669)) ([ded762a](https://github.com/tmac1973/llama-toolchest/commit/ded762af50073f56cb79e26321504290052e92b5))
* **generation:** fill copied sets' missing files with Hugging Face links ([#671](https://github.com/tmac1973/llama-toolchest/issues/671)) ([9584116](https://github.com/tmac1973/llama-toolchest/commit/9584116fb0de06a48e0ca41329229e67e2c47d76))
* **generation:** parse Hugging Face file links and pin repo revisions ([#668](https://github.com/tmac1973/llama-toolchest/issues/668)) ([693427a](https://github.com/tmac1973/llama-toolchest/commit/693427a68d7d07eb7b639afd84a4dac2f834cdb9))
* **generation:** read sd-server recipes from upstream recipe files ([#652](https://github.com/tmac1973/llama-toolchest/issues/652)) ([404e774](https://github.com/tmac1973/llama-toolchest/commit/404e77492dbd1799003af57834a52df70fa277b4))
* **generation:** use the newest sd build's recipes and check them at start ([#655](https://github.com/tmac1973/llama-toolchest/issues/655)) ([732fd56](https://github.com/tmac1973/llama-toolchest/commit/732fd564bba5ac486fd28661eab3e70641af9802))
* **models:** list and download mainline copies named *.gguf_file ([#659](https://github.com/tmac1973/llama-toolchest/issues/659)) ([a7530e5](https://github.com/tmac1973/llama-toolchest/commit/a7530e5c76797563f63e76e3ad33ce31a2f4c86e))
* **monitor:** read Apple Silicon unified memory as the GPU's memory on macOS ([#661](https://github.com/tmac1973/llama-toolchest/issues/661)) ([4a04ed6](https://github.com/tmac1973/llama-toolchest/commit/4a04ed6484644c93df59865aa9319b1a3f380d6c))
* **setup:** install and run on macOS, and document it ([#667](https://github.com/tmac1973/llama-toolchest/issues/667)) ([56db436](https://github.com/tmac1973/llama-toolchest/commit/56db43628851161cc76393a5d7384a3b24be7c76))
* **ui:** group the custom set recipe list and show why recipes are not available ([#656](https://github.com/tmac1973/llama-toolchest/issues/656)) ([03a939a](https://github.com/tmac1973/llama-toolchest/commit/03a939aa2e7a20e3836632016e3882c18bee8d0d))
* **ui:** prefill a new custom set from its recipe's defaults ([#658](https://github.com/tmac1973/llama-toolchest/issues/658)) ([8852b25](https://github.com/tmac1973/llama-toolchest/commit/8852b25adb77bbc06911feab6012c70cbed9f021))


### Bug Fixes

* **autoconfig:** count loop-core CPU experts and plan a 256 prompt batch for Inkling ([#677](https://github.com/tmac1973/llama-toolchest/issues/677)) ([523cc7a](https://github.com/tmac1973/llama-toolchest/commit/523cc7aae96806673610d641db465e70c9e1893b))
* **autoconfig:** plan looped models such as Inkling 2 Mini so they load ([#674](https://github.com/tmac1973/llama-toolchest/issues/674)) ([527e89f](https://github.com/tmac1973/llama-toolchest/commit/527e89fa19d42100cbf2d9f962e1e1fdc3ec9fb8)), closes [#672](https://github.com/tmac1973/llama-toolchest/issues/672)
* **builder:** copy .dylib libraries so macOS builds can start ([#660](https://github.com/tmac1973/llama-toolchest/issues/660)) ([37df834](https://github.com/tmac1973/llama-toolchest/commit/37df834b79664b8c6a92d0f841c6f75f54d85284))
* **builds:** keep saved flag sets per project ([#663](https://github.com/tmac1973/llama-toolchest/issues/663)) ([cf15f68](https://github.com/tmac1973/llama-toolchest/commit/cf15f681712ba02b049a9330ae2b3df87fd075f1))
* **download:** explain Hugging Face 401/403 errors and what to do ([#657](https://github.com/tmac1973/llama-toolchest/issues/657)) ([ab0d9e2](https://github.com/tmac1973/llama-toolchest/commit/ab0d9e24fe5dbd60d3948140639cc3ff37abc98e))
* **generation:** refuse gated files at Add set, remove empty folders on delete, fix Resume wording ([#676](https://github.com/tmac1973/llama-toolchest/issues/676)) ([72bcf04](https://github.com/tmac1973/llama-toolchest/commit/72bcf04831f691f1160c47f7325bba5fe1d61118))
* **huggingface:** say "try again" in the gated-model message ([#678](https://github.com/tmac1973/llama-toolchest/issues/678)) ([cadd4bf](https://github.com/tmac1973/llama-toolchest/commit/cadd4bf6553a2db52c4e399a7b45ed396bebeb87))
* **planner:** count GPU and system memory as one pool on Apple Silicon ([#665](https://github.com/tmac1973/llama-toolchest/issues/665)) ([59be312](https://github.com/tmac1973/llama-toolchest/commit/59be312f034293c859a683da8c8bc2a4d0f43e99))
* **planner:** say "on the CPU" on Apple Silicon and plan threads for performance cores ([#673](https://github.com/tmac1973/llama-toolchest/issues/673)) ([5aa5489](https://github.com/tmac1973/llama-toolchest/commit/5aa5489613364f990e95c93b5860f3db92247240))

## [2.62.0](https://github.com/tmac1973/llama-toolchest/compare/v2.61.0...v2.62.0) (2026-11-20)


### Features

* **server:** prompt cache hits, fork instances and a reset in Live Performance ([#650](https://github.com/tmac1973/llama-toolchest/issues/650)) ([51ad593](https://github.com/tmac1973/llama-toolchest/commit/51ad5935fc858e389d400596c1bf30a97cf1b268)), closes [#648](https://github.com/tmac1973/llama-toolchest/issues/648)


### Bug Fixes

* **ui:** make model names readable in the live traffic list ([#647](https://github.com/tmac1973/llama-toolchest/issues/647)) ([78f5e1d](https://github.com/tmac1973/llama-toolchest/commit/78f5e1d33bddf63798be5bb4b1b9b1e904196589))

## [2.61.0](https://github.com/tmac1973/llama-toolchest/compare/v2.60.0...v2.61.0) (2026-11-20)


### Features

* **server:** live traffic viewer for API requests ([#646](https://github.com/tmac1973/llama-toolchest/issues/646)) ([eae8ba7](https://github.com/tmac1973/llama-toolchest/commit/eae8ba7f7811b3e4482834c246ddae0c52b15897))


### Bug Fixes

* **engine-notes:** keep a generation backend's error when it prints its help text ([#640](https://github.com/tmac1973/llama-toolchest/issues/640)) ([4c51664](https://github.com/tmac1973/llama-toolchest/commit/4c516645e3a9b22dea649a0158b06c1fc02752af))
* **forks:** listen on all addresses so the fork's web UI is reachable ([#643](https://github.com/tmac1973/llama-toolchest/issues/643)) ([0aa5d7a](https://github.com/tmac1973/llama-toolchest/commit/0aa5d7aa09516bf0f35846b6fd45db7afcf5f676))
* **ui:** make the fork and generation instance log dialogs bigger ([#644](https://github.com/tmac1973/llama-toolchest/issues/644)) ([6f7edf1](https://github.com/tmac1973/llama-toolchest/commit/6f7edf16313cc81962dd97e3761aea867b5ab8f9))

## [2.60.0](https://github.com/tmac1973/llama-toolchest/compare/v2.59.1...v2.60.0) (2026-11-15)


### Features

* **engine-notes:** record generation backend starts, crashes and failed starts ([#638](https://github.com/tmac1973/llama-toolchest/issues/638)) ([b7cb6f1](https://github.com/tmac1973/llama-toolchest/commit/b7cb6f11c1d6c6992b5a83329614465f156c5fe0))
* **engine-notes:** show the cause of each failure, warn only on failures that matter, and download the JSON ([#637](https://github.com/tmac1973/llama-toolchest/issues/637)) ([2c742bc](https://github.com/tmac1973/llama-toolchest/commit/2c742bc9822424b214a224c0280616ca93b06882))


### Bug Fixes

* **autotune:** stop failed draft and tensor-split settings from skipping or retrying cells they should not ([#636](https://github.com/tmac1973/llama-toolchest/issues/636)) ([dd4dacc](https://github.com/tmac1973/llama-toolchest/commit/dd4daccbb4c81e87b0bc940a0816d308591a1af4))

## [2.59.1](https://github.com/tmac1973/llama-toolchest/compare/v2.59.0...v2.59.1) (2026-11-15)


### Bug Fixes

* **builder:** count a patch set release's temporary blocks (n_default) ([#634](https://github.com/tmac1973/llama-toolchest/issues/634)) ([cade5b7](https://github.com/tmac1973/llama-toolchest/commit/cade5b71a28e960c1cb898e26edeb5769dcaa1f4))

## [2.59.0](https://github.com/tmac1973/llama-toolchest/compare/v2.58.0...v2.59.0) (2026-11-13)


### Features

* **autotune:** measure the smallest MoE cache with a CPU share of 0.9 ([#630](https://github.com/tmac1973/llama-toolchest/issues/630)) ([d3d7bd3](https://github.com/tmac1973/llama-toolchest/commit/d3d7bd321116ad3b48bc732a6f0f52010c62ef15))
* **config:** offer the f8_e4m3 KV cache type from llama.cpp b12274 ([#629](https://github.com/tmac1973/llama-toolchest/issues/629)) ([7fa5909](https://github.com/tmac1973/llama-toolchest/commit/7fa590987be7f7cb4603f4e0cf70940f10e28bdc))
* **moe:** add the MoE cache CPU share (--moe-cache-cpu-share) ([#628](https://github.com/tmac1973/llama-toolchest/issues/628)) ([dff8d44](https://github.com/tmac1973/llama-toolchest/commit/dff8d442be935c729db58493ea44d601c4fb769b))


### Bug Fixes

* **autotune:** size the MoE cache on the whole cards a profile needs ([#632](https://github.com/tmac1973/llama-toolchest/issues/632)) ([e589609](https://github.com/tmac1973/llama-toolchest/commit/e5896090656de5026298cd2b3a01935743c48a14))
* **memreport:** count llama.cpp v1.0.0's new GPU buffers; add the v1.0.0 review ([#626](https://github.com/tmac1973/llama-toolchest/issues/626)) ([d507084](https://github.com/tmac1973/llama-toolchest/commit/d50708429d617c3f9ff06d52b8e2869c1e3e0e84))
* **vram:** count MTP models' KV caches and drafter scratch as llama.cpp allocates them ([#631](https://github.com/tmac1973/llama-toolchest/issues/631)) ([f3a6761](https://github.com/tmac1973/llama-toolchest/commit/f3a6761aa8f491d542dfd96085bb7b67017dcb01))

## [2.58.0](https://github.com/tmac1973/llama-toolchest/compare/v2.57.1...v2.58.0) (2026-11-12)


### Features

* **benchmarks:** save a result's settings as a profile with Use ([#621](https://github.com/tmac1973/llama-toolchest/issues/621)) ([3cb735d](https://github.com/tmac1973/llama-toolchest/commit/3cb735dd054ddb21d02066ea6568c7b5d0b670a1))
* **models:** link each chat model to its repository's files on the Download page ([#619](https://github.com/tmac1973/llama-toolchest/issues/619)) ([82fcffb](https://github.com/tmac1973/llama-toolchest/commit/82fcffb50cb8082a8aeb1150caf6b2907e374a8d))


### Bug Fixes

* **autotune:** bring every goal's winner to the confirming stage ([#624](https://github.com/tmac1973/llama-toolchest/issues/624)) ([44db7c2](https://github.com/tmac1973/llama-toolchest/commit/44db7c257f081925d12ac057719b47a1d9dd865b))
* **benchmark:** edit a different file in each coding repetition ([#623](https://github.com/tmac1973/llama-toolchest/issues/623)) ([b0051ef](https://github.com/tmac1973/llama-toolchest/commit/b0051ef12ea2834f5688573fa4006f1398e2acaa))
* **benchmark:** wait for a router that is still starting before a job takes it over ([#625](https://github.com/tmac1973/llama-toolchest/issues/625)) ([80c9209](https://github.com/tmac1973/llama-toolchest/commit/80c920906af79712757be5dccee6d3734871fea1))

## [2.57.1](https://github.com/tmac1973/llama-toolchest/compare/v2.57.0...v2.57.1) (2026-11-11)


### Bug Fixes

* **autotune:** read every repetition and stop noisy settings winning ([#617](https://github.com/tmac1973/llama-toolchest/issues/617)) ([2dce9d1](https://github.com/tmac1973/llama-toolchest/commit/2dce9d1d03d0ab5754f3ee08167d41fe0fa3dbdc))

## [2.57.0](https://github.com/tmac1973/llama-toolchest/compare/v2.56.0...v2.57.0) (2026-11-10)


### Features

* **models:** keep the vision projector in system RAM ([#610](https://github.com/tmac1973/llama-toolchest/issues/610)) ([8b6956a](https://github.com/tmac1973/llama-toolchest/commit/8b6956acef0d4bc6e7f79e4c7b16f099057a90dc))
* **models:** pair a vision projector from another repository ([#611](https://github.com/tmac1973/llama-toolchest/issues/611)) ([289095e](https://github.com/tmac1973/llama-toolchest/commit/289095ef4eb9185f977dbceef046c882c6437ddc))


### Bug Fixes

* **autotune:** only try draft models related to the target ([#614](https://github.com/tmac1973/llama-toolchest/issues/614)) ([3e96935](https://github.com/tmac1973/llama-toolchest/commit/3e96935690d31cafc37214b2981a26ad8b97e32f))
* **builder:** pin a lone ROCm install when hipconfig sits outside it ([#615](https://github.com/tmac1973/llama-toolchest/issues/615)) ([cf8eb97](https://github.com/tmac1973/llama-toolchest/commit/cf8eb9756bc62b2f47cb6a5f7f71600e6084f355))
* **ui:** keep the Configure form when the projector offer loads ([#613](https://github.com/tmac1973/llama-toolchest/issues/613)) ([303a8c5](https://github.com/tmac1973/llama-toolchest/commit/303a8c5e8b8d01a37b4bd3e5c35f4a3b518c0f06))
* **ui:** show test loads where they run on the sidebar's GPU map ([#616](https://github.com/tmac1973/llama-toolchest/issues/616)) ([ba1a19c](https://github.com/tmac1973/llama-toolchest/commit/ba1a19c0d2e66ca39bdd82ba64f98be615cc37db))

## [2.56.0](https://github.com/tmac1973/llama-toolchest/compare/v2.55.0...v2.56.0) (2026-11-09)


### Features

* **forks:** run an Avalon instance on two GPUs ([#607](https://github.com/tmac1973/llama-toolchest/issues/607)) ([50482c7](https://github.com/tmac1973/llama-toolchest/commit/50482c7b90891e6d0d5bafb8bbf5449f5b8739ea)), closes [#606](https://github.com/tmac1973/llama-toolchest/issues/606)

## [2.55.0](https://github.com/tmac1973/llama-toolchest/compare/v2.54.0...v2.55.0) (2026-11-08)


### Features

* **api:** list the default model name in /v1/models ([#598](https://github.com/tmac1973/llama-toolchest/issues/598)) ([#604](https://github.com/tmac1973/llama-toolchest/issues/604)) ([53e7ead](https://github.com/tmac1973/llama-toolchest/commit/53e7ead9e99fa8f1149da360b4a3c2539cd80213))
* **config:** add default model settings and last-used state file ([#598](https://github.com/tmac1973/llama-toolchest/issues/598)) ([#600](https://github.com/tmac1973/llama-toolchest/issues/600)) ([9abdb7f](https://github.com/tmac1973/llama-toolchest/commit/9abdb7f07c3df84b410c627a2cdccc2fbd880241))
* **proxy:** record the last-used chat model and fork use times ([#598](https://github.com/tmac1973/llama-toolchest/issues/598)) ([#602](https://github.com/tmac1973/llama-toolchest/issues/602)) ([4a93939](https://github.com/tmac1973/llama-toolchest/commit/4a9393990a85529af4c07d0fe683011caa689600))
* **proxy:** resolve the default model name for chat requests ([#598](https://github.com/tmac1973/llama-toolchest/issues/598)) ([#603](https://github.com/tmac1973/llama-toolchest/issues/603)) ([9be8081](https://github.com/tmac1973/llama-toolchest/commit/9be808190ed189247f247ffae4551c52401bc119))
* **ui:** add the Default model card and badge ([#598](https://github.com/tmac1973/llama-toolchest/issues/598)) ([#605](https://github.com/tmac1973/llama-toolchest/issues/605)) ([3988045](https://github.com/tmac1973/llama-toolchest/commit/398804527cd2b0709e99fe7bc6c3a4c716c1e9f8))

## [2.54.0](https://github.com/tmac1973/llama-toolchest/compare/v2.53.0...v2.54.0) (2026-11-07)


### Features

* **settings:** allow a GPU memory margin below 1 GiB ([#584](https://github.com/tmac1973/llama-toolchest/issues/584)) ([193057f](https://github.com/tmac1973/llama-toolchest/commit/193057ffe4302d71ef73ea74c60166c748400477))


### Bug Fixes

* **bench:** restore the user's memory mode after a benchmark job ([#597](https://github.com/tmac1973/llama-toolchest/issues/597)) ([bf9491b](https://github.com/tmac1973/llama-toolchest/commit/bf9491b241bf2d72a3df6be8e7a42050519286a0))
* **downloads:** keep failed downloads visible until dismissed ([#588](https://github.com/tmac1973/llama-toolchest/issues/588)) ([31760d5](https://github.com/tmac1973/llama-toolchest/commit/31760d52b4360445bc79200cfae360067c91e91b))
* keep corrupt builder files, report failed model deletes and bad ace-server status ([#591](https://github.com/tmac1973/llama-toolchest/issues/591)) ([dd253cc](https://github.com/tmac1973/llama-toolchest/commit/dd253cca003e4ebaf416ee3387f6204c18b3275d)), closes [#590](https://github.com/tmac1973/llama-toolchest/issues/590)
* redact URLs in logs, harden the backup export and config, align log wording ([#595](https://github.com/tmac1973/llama-toolchest/issues/595)) ([eecc42c](https://github.com/tmac1973/llama-toolchest/commit/eecc42c942a540d290a86c7fe9790b90e8ce2b24)), closes [#590](https://github.com/tmac1973/llama-toolchest/issues/590)
* **vram:** plan llama.cpp's pipeline copies only where they fit on CUDA ([#583](https://github.com/tmac1973/llama-toolchest/issues/583)) ([91c9eca](https://github.com/tmac1973/llama-toolchest/commit/91c9ecac037ab0cfad8d3c826b066cf4b2a26502)), closes [#582](https://github.com/tmac1973/llama-toolchest/issues/582)
* **vram:** plan one pipeline copy with CPU experts, the MoE cache or partial offload ([#586](https://github.com/tmac1973/llama-toolchest/issues/586)) ([e19763a](https://github.com/tmac1973/llama-toolchest/commit/e19763ac316675be13ba055236c2610d9d522577))
* **vram:** read pipeline-off flags from Extra Flags, keep the indexer mask whole ([#587](https://github.com/tmac1973/llama-toolchest/issues/587)) ([2cd7b69](https://github.com/tmac1973/llama-toolchest/commit/2cd7b6904bef0fa010a298de42ea5ddfe0f0a0e5))


### Refactors

* share the instance manager, store file code and handlers of forks and generation ([#593](https://github.com/tmac1973/llama-toolchest/issues/593)) ([6375433](https://github.com/tmac1973/llama-toolchest/commit/63754333a4fae39db07ef0b56cb2808e59673d58)), closes [#590](https://github.com/tmac1973/llama-toolchest/issues/590)
* share the read-only store guard, router and fork URLs, bearer token and log line cleanup ([#592](https://github.com/tmac1973/llama-toolchest/issues/592)) ([313394c](https://github.com/tmac1973/llama-toolchest/commit/313394c5fc0f200af9ec42cdb4e8b1cbb6abd281)), closes [#590](https://github.com/tmac1973/llama-toolchest/issues/590)

## [2.53.0](https://github.com/tmac1973/llama-toolchest/compare/v2.52.0...v2.53.0) (2026-11-06)


### Features

* **builds:** build llama.cpp with the RDNA boosts patch set ([#562](https://github.com/tmac1973/llama-toolchest/issues/562)) ([baa786a](https://github.com/tmac1973/llama-toolchest/commit/baa786a5eba5a1e8d767ffd761aca90e6c753c4d))
* **builds:** patch set releases — order by base, base in build IDs, list recent releases ([#564](https://github.com/tmac1973/llama-toolchest/issues/564)) ([cbc6702](https://github.com/tmac1973/llama-toolchest/commit/cbc67025fca69cd8dc1d8c6440f7af68c3859862))
* **forks:** build Avalon from its latest commit instead of a pinned one ([#568](https://github.com/tmac1973/llama-toolchest/issues/568)) ([30a0353](https://github.com/tmac1973/llama-toolchest/commit/30a0353f84aa686133c477867413d9300d023305))
* **gpus:** show each card's PCIe link to the CPU ([#558](https://github.com/tmac1973/llama-toolchest/issues/558)) ([79f5030](https://github.com/tmac1973/llama-toolchest/commit/79f503091cc1bb40d68cbe96ad1c70f38f755a07))
* **settings:** clearer Eviction card, 1 GiB margin minimum, Help on eviction ([#570](https://github.com/tmac1973/llama-toolchest/issues/570)) ([4451e86](https://github.com/tmac1973/llama-toolchest/commit/4451e862113c635a280d15bbf9e241f893902bd3))
* **settings:** GPU memory margin in GiB, per GPU, default 0 ([#565](https://github.com/tmac1973/llama-toolchest/issues/565)) ([#566](https://github.com/tmac1973/llama-toolchest/issues/566)) ([1edda09](https://github.com/tmac1973/llama-toolchest/commit/1edda09e9140157f868937ae2d9b4c936bf00feb))
* **ui:** add docsURL template function and check app links to the docs ([#574](https://github.com/tmac1973/llama-toolchest/issues/574)) ([14fbbac](https://github.com/tmac1973/llama-toolchest/commit/14fbbac5b79a1e7842bda503c21d2cf4e96d051a))


### Bug Fixes

* **benchmark:** end a cell as soon as llama-server hangs ([#559](https://github.com/tmac1973/llama-toolchest/issues/559)) ([39dfe3c](https://github.com/tmac1973/llama-toolchest/commit/39dfe3c58cf445f29a74cf04e2d7667bfc84162c))
* **engine-notes:** count a crash as a crash when a stop follows it ([#557](https://github.com/tmac1973/llama-toolchest/issues/557)) ([8a5ef95](https://github.com/tmac1973/llama-toolchest/commit/8a5ef9517de46287ac8c662a353b6c2083238378))
* **monitor:** fall back to sysfs when rocm-smi leaves out a KFD GPU ([#579](https://github.com/tmac1973/llama-toolchest/issues/579)) ([d9bf5f4](https://github.com/tmac1973/llama-toolchest/commit/d9bf5f409aba6b3d051635db67349d10f79dd87b))
* **server:** let llama-server decide when a load fits in toolchest mode ([#561](https://github.com/tmac1973/llama-toolchest/issues/561)) ([#563](https://github.com/tmac1973/llama-toolchest/issues/563)) ([0ff2bc5](https://github.com/tmac1973/llama-toolchest/commit/0ff2bc53e6455dd642b44bf6df86e02a7726045c))
* **ui:** keep the custom context size box open when Custom is chosen ([#567](https://github.com/tmac1973/llama-toolchest/issues/567)) ([190946d](https://github.com/tmac1973/llama-toolchest/commit/190946d35ef3650af22def7778ddd94e7eec80e4))
* **ui:** keep what is on screen in place when htmx swaps it ([#581](https://github.com/tmac1973/llama-toolchest/issues/581))3 ([590e8d5](https://github.com/tmac1973/llama-toolchest/commit/590e8d5e23e093dc9c095cc750de7b2d6462c9a3))
* **ui:** stop the whole-GPUs note overlapping its toggle in Autoconfigure ([#555](https://github.com/tmac1973/llama-toolchest/issues/555)) ([3f3d61e](https://github.com/tmac1973/llama-toolchest/commit/3f3d61e9d4a2fe17b97bbb0665b7aa63cd0f93da))

## [2.52.0](https://github.com/tmac1973/llama-toolchest/compare/v2.51.0...v2.52.0) (2026-11-04)


### Features

* **settings:** one Eviction card for all unload settings ([#553](https://github.com/tmac1973/llama-toolchest/issues/553)) ([2d90f19](https://github.com/tmac1973/llama-toolchest/commit/2d90f190c4db52d71f230f0a5a2d410d8c184eca)), closes [#552](https://github.com/tmac1973/llama-toolchest/issues/552)

## [2.51.0](https://github.com/tmac1973/llama-toolchest/compare/v2.50.0...v2.51.0) (2026-11-04)


### Features

* **engine-notes:** record why toolchest unloaded a model ([#543](https://github.com/tmac1973/llama-toolchest/issues/543)) ([017a26a](https://github.com/tmac1973/llama-toolchest/commit/017a26a9be21c7f4e03fdd4f2012d364f8063d99))
* **server:** keep several models loaded with generation backends on ([#545](https://github.com/tmac1973/llama-toolchest/issues/545)) ([cb96bba](https://github.com/tmac1973/llama-toolchest/commit/cb96bba9756df27f27c499664a1eda799f285bb0))
* **server:** track last use of each LLM and list the idle ones ([#542](https://github.com/tmac1973/llama-toolchest/issues/542)) ([8d92371](https://github.com/tmac1973/llama-toolchest/commit/8d923714e916a3bdabc5213bfe03957289f4aa96))
* **server:** unload idle LLMs by VRAM before a load in toolchest memory mode ([#544](https://github.com/tmac1973/llama-toolchest/issues/544)) ([572be64](https://github.com/tmac1973/llama-toolchest/commit/572be64c9b769f3a6ea9486879860968bfecbbce))
* **ui:** list served embedding and reranking models on the Server tab ([#538](https://github.com/tmac1973/llama-toolchest/issues/538)) ([bc0868f](https://github.com/tmac1973/llama-toolchest/commit/bc0868f3770d2dc5d6c1661324a496d610b32a09))


### Bug Fixes

* **models:** estimate embedding and reranking models from their own buffers ([#547](https://github.com/tmac1973/llama-toolchest/issues/547)) ([267af22](https://github.com/tmac1973/llama-toolchest/commit/267af22ce2f691766b706fcebc8090e1dd033534))
* **proxy:** stop waiting when the router reports a failed load ([#550](https://github.com/tmac1973/llama-toolchest/issues/550)) ([e1ede80](https://github.com/tmac1973/llama-toolchest/commit/e1ede8041181154830cdaee6409aae478e5383cb))
* **server:** count loaded models once when checking room on a card ([#549](https://github.com/tmac1973/llama-toolchest/issues/549)) ([70339bd](https://github.com/tmac1973/llama-toolchest/commit/70339bdb33b4b2eb69bd1569a672d9929e54ad10))
* **server:** refuse a load that can never fit before unloading anything ([#548](https://github.com/tmac1973/llama-toolchest/issues/548)) ([404b659](https://github.com/tmac1973/llama-toolchest/commit/404b6597771b9b96b1b2f61d67552e172202b571))
* **setup:** status reports the host install when one is present ([#551](https://github.com/tmac1973/llama-toolchest/issues/551)) ([62406a3](https://github.com/tmac1973/llama-toolchest/commit/62406a3d5c20c0ee96dcd6c6571e22b2a303e72e))

## [2.50.0](https://github.com/tmac1973/llama-toolchest/compare/v2.49.0...v2.50.0) (2026-11-03)


### Features

* **autoconfig:** option to plan on the whole GPUs with an even split ([#534](https://github.com/tmac1973/llama-toolchest/issues/534)) ([8c541e8](https://github.com/tmac1973/llama-toolchest/commit/8c541e88e2408175e822981a1d8d9548983106ad))
* **models:** per-model default system prompt added by the proxy ([#529](https://github.com/tmac1973/llama-toolchest/issues/529)) ([263612e](https://github.com/tmac1973/llama-toolchest/commit/263612e3006a9e43131794c2cc821f6dc930a740))
* **models:** reranking model support ([#535](https://github.com/tmac1973/llama-toolchest/issues/535)) ([be704d0](https://github.com/tmac1973/llama-toolchest/commit/be704d0642471674e9da1b380a4633b9cdf7a771))
* **ui:** sidebar badge when a newer toolchest release is out ([#536](https://github.com/tmac1973/llama-toolchest/issues/536)) ([7c24f54](https://github.com/tmac1973/llama-toolchest/commit/7c24f548b5d2491b2f2e74aa6bd8b144d7c11d1f))


### Bug Fixes

* **autoconfig:** plan the fit with the card's draft model; stop warmup retries on out-of-memory ([#531](https://github.com/tmac1973/llama-toolchest/issues/531)) ([b727c77](https://github.com/tmac1973/llama-toolchest/commit/b727c770445dea18ebb0ce48d3bf8cbae3add31e))
* **benchmark:** restart the router for models turned on since it started ([#533](https://github.com/tmac1973/llama-toolchest/issues/533)) ([c309ad8](https://github.com/tmac1973/llama-toolchest/commit/c309ad830a917df5f9b5046b2bf1af6ecf26e0d7))
* **ui:** show the Reranking Models section before any reranker is downloaded ([#537](https://github.com/tmac1973/llama-toolchest/issues/537)) ([e9a249e](https://github.com/tmac1973/llama-toolchest/commit/e9a249ed87cc99e17f7f8e9b3c8cd1f25f56bf43))

## [2.49.0](https://github.com/tmac1973/llama-toolchest/compare/v2.48.0...v2.49.0) (2026-11-01)


### Features

* **gen:** add flag reasons, slot labels and custom set limits ([#519](https://github.com/tmac1973/llama-toolchest/issues/519)) ([1fa60df](https://github.com/tmac1973/llama-toolchest/commit/1fa60df8586f79fd35a5dfde9f957c128db7e8ce))
* **gen:** copy any generation set into a custom set ([#524](https://github.com/tmac1973/llama-toolchest/issues/524)) ([5340d12](https://github.com/tmac1973/llama-toolchest/commit/5340d12474ce6200eeecb4fb22194a26b0c291fe))
* **gen:** custom set form with a field per slot, file suggestions and file checks ([#523](https://github.com/tmac1973/llama-toolchest/issues/523)) ([9165a9e](https://github.com/tmac1973/llama-toolchest/commit/9165a9e550dc9951975fa5e261a28bfb700c56ab))
* **gen:** describe how a set runs, from the same code that launches it ([#521](https://github.com/tmac1973/llama-toolchest/issues/521)) ([cd62904](https://github.com/tmac1973/llama-toolchest/commit/cd62904470a0af94d9c1113ea6fcd5887590aaa4))
* **gen:** edit a custom set's files and settings ([#525](https://github.com/tmac1973/llama-toolchest/issues/525)) ([b11ae00](https://github.com/tmac1973/llama-toolchest/commit/b11ae008f541923da6e37713f1941ebe1472a42b))
* **gen:** show how each generation set runs in a Details dialog ([#522](https://github.com/tmac1973/llama-toolchest/issues/522)) ([b96febb](https://github.com/tmac1973/llama-toolchest/commit/b96febb2a0af8c84f9a9e48c3782cd2d68e10d7a))


### Bug Fixes

* **gen:** show the backend's last error line on a failed start, and keep files another set uses by any path ([#517](https://github.com/tmac1973/llama-toolchest/issues/517)) ([baa1db4](https://github.com/tmac1973/llama-toolchest/commit/baa1db47282df0b61932a1272097d3376b2f319b))
* **ui:** open the API reference in a new tab ([#520](https://github.com/tmac1973/llama-toolchest/issues/520)) ([9843255](https://github.com/tmac1973/llama-toolchest/commit/98432556885b8c2cfaca2b32614f0ab6754081ef))

## [2.48.0](https://github.com/tmac1973/llama-toolchest/compare/v2.47.0...v2.48.0) (2026-11-01)


### Features

* **gen:** show what every catalogue set takes as tags ([#510](https://github.com/tmac1973/llama-toolchest/issues/510)) ([#512](https://github.com/tmac1973/llama-toolchest/issues/512)) ([1270f06](https://github.com/tmac1973/llama-toolchest/commit/1270f061468cf1c5f240743e4dc1f7d911287d37))


### Bug Fixes

* **forks:** list running fork instances in /api/service/loaded-models ([#511](https://github.com/tmac1973/llama-toolchest/issues/511)) ([2f03d52](https://github.com/tmac1973/llama-toolchest/commit/2f03d527fbaf18e327a269383bf242adf4145761))

## [2.47.0](https://github.com/tmac1973/llama-toolchest/compare/v2.46.4...v2.47.0) (2026-11-01)


### Features

* **api:** list images.jobs.edits in meta.api for edit-capable sets ([#483](https://github.com/tmac1973/llama-toolchest/issues/483)) ([5071359](https://github.com/tmac1973/llama-toolchest/commit/50713590286c5955c53a0592f40e902738070878)), closes [#482](https://github.com/tmac1973/llama-toolchest/issues/482)
* **forks:** add the curated forks package with Avalon ([#498](https://github.com/tmac1973/llama-toolchest/issues/498)) ([7fad858](https://github.com/tmac1973/llama-toolchest/commit/7fad85856e7a6072b7dcfab71ab5b7c0faacad07))
* **forks:** add the llama.cpp forks opt-in setting ([#497](https://github.com/tmac1973/llama-toolchest/issues/497)) ([55f5f22](https://github.com/tmac1973/llama-toolchest/commit/55f5f22b9d471b37869795520e139e07110b98bc))
* **forks:** build curated forks from the Builds page ([#499](https://github.com/tmac1973/llama-toolchest/issues/499)) ([3f0a4cc](https://github.com/tmac1973/llama-toolchest/commit/3f0a4cc6f5aad88063922e0a2573e88d25da3deb))
* **forks:** download a fork's model set from the Models page ([#500](https://github.com/tmac1973/llama-toolchest/issues/500)) ([b4aedf7](https://github.com/tmac1973/llama-toolchest/commit/b4aedf776661a93a2024b61bda10b6a84659f4aa))
* **forks:** manage fork instances on the Server page ([#506](https://github.com/tmac1973/llama-toolchest/issues/506)) ([a9afce1](https://github.com/tmac1973/llama-toolchest/commit/a9afce1d4f05368cc54526313a50195802587b50))
* **forks:** route API requests to running fork instances ([#507](https://github.com/tmac1973/llama-toolchest/issues/507)) ([5e7613b](https://github.com/tmac1973/llama-toolchest/commit/5e7613b3c4ec991bb32c8b4729508d6342cfd66b))
* **forks:** run fork instances on a reserved GPU ([#502](https://github.com/tmac1973/llama-toolchest/issues/502)) ([e3113b7](https://github.com/tmac1973/llama-toolchest/commit/e3113b7c30342d944159990ccf54390194776189))
* **gen:** accept multipart edit jobs on /v1/images/jobs ([#480](https://github.com/tmac1973/llama-toolchest/issues/480)) ([1ae36f1](https://github.com/tmac1973/llama-toolchest/commit/1ae36f14d9b1d497cd8cfb1a813dfab4f332cd60)), closes [#347](https://github.com/tmac1973/llama-toolchest/issues/347)
* **gen:** add ESRGAN upscaling with an upscaler set and /v1/images/upscale ([#485](https://github.com/tmac1973/llama-toolchest/issues/485)) ([9ba643d](https://github.com/tmac1973/llama-toolchest/commit/9ba643def7e6ffc3ec7b1af65bc2552506bcb8f5)), closes [#347](https://github.com/tmac1973/llama-toolchest/issues/347)
* **gen:** advertise edit image limit, upscale factor and ACE stems; keep capabilities current ([#490](https://github.com/tmac1973/llama-toolchest/issues/490)) ([#491](https://github.com/tmac1973/llama-toolchest/issues/491)) ([1c66964](https://github.com/tmac1973/llama-toolchest/commit/1c669642d03e4f1e138de1f6922456e09435c3d0))
* **generation:** add a Qwen-Image 2.1 Turbo Edit set ([#484](https://github.com/tmac1973/llama-toolchest/issues/484)) ([584bded](https://github.com/tmac1973/llama-toolchest/commit/584bdedd74f7d4c69c62869fcf6bc3a7fcd35537)), closes [#347](https://github.com/tmac1973/llama-toolchest/issues/347)
* **gen:** let users choose a generation instance's port ([#487](https://github.com/tmac1973/llama-toolchest/issues/487)) ([39dcf85](https://github.com/tmac1973/llama-toolchest/commit/39dcf85b175e0346910753c568468fd5de7e2aef)), closes [#486](https://github.com/tmac1973/llama-toolchest/issues/486)
* **gen:** refuse edits past max_edit_images and measure an edit at the limit ([#492](https://github.com/tmac1973/llama-toolchest/issues/492)) ([#493](https://github.com/tmac1973/llama-toolchest/issues/493)) ([ab961a4](https://github.com/tmac1973/llama-toolchest/commit/ab961a4dacc9d6b1e519297b8ccac01b0fb962b6))
* **setup:** list the ROCm 10 base image releases and mark the current one ([#481](https://github.com/tmac1973/llama-toolchest/issues/481)) ([0f148c2](https://github.com/tmac1973/llama-toolchest/commit/0f148c24228e7de1163471a02173aa9766c8fe64))
* **setup:** offer to install pnpm in host mode and report it in deps ([#477](https://github.com/tmac1973/llama-toolchest/issues/477)) ([68ea21b](https://github.com/tmac1973/llama-toolchest/commit/68ea21be71e35c2d686b441ebaae49c15968c457))


### Bug Fixes

* **downloader:** check each shard against its own size ([#505](https://github.com/tmac1973/llama-toolchest/issues/505)) ([3f5329b](https://github.com/tmac1973/llama-toolchest/commit/3f5329bd3c8fb3f43490fb9ba494b15f9da9118f))
* **downloader:** download again a finished file of the wrong size ([#501](https://github.com/tmac1973/llama-toolchest/issues/501)) ([1b724d8](https://github.com/tmac1973/llama-toolchest/commit/1b724d8aa29c3b98f2ec7c10cada5214b35c65fc))
* **downloader:** put a complete .part in place instead of failing with 416 ([#504](https://github.com/tmac1973/llama-toolchest/issues/504)) ([0cc3850](https://github.com/tmac1973/llama-toolchest/commit/0cc3850f59578790d919415535a2e9c15073d833))
* **forks:** let a fork start beside stopped generation instances that auto-evict frees ([#509](https://github.com/tmac1973/llama-toolchest/issues/509)) ([c472f57](https://github.com/tmac1973/llama-toolchest/commit/c472f5707ebf380547b34bb1742c9302f5cca26b))
* **gen:** clearer port conflict error and Edit tooltip ([#488](https://github.com/tmac1973/llama-toolchest/issues/488)) ([dbc717e](https://github.com/tmac1973/llama-toolchest/commit/dbc717ec5c183cfb3a7710964892ba928a7480e2))
* **music:** report the length of the audio made, not the requested duration ([#479](https://github.com/tmac1973/llama-toolchest/issues/479)) ([1ab7f7d](https://github.com/tmac1973/llama-toolchest/commit/1ab7f7df8ff83a951d8db7f02cb5ad7d38a9cf23)), closes [#399](https://github.com/tmac1973/llama-toolchest/issues/399)
* **setup:** find a compose install after setup.sh down ([#489](https://github.com/tmac1973/llama-toolchest/issues/489)) ([4d8b603](https://github.com/tmac1973/llama-toolchest/commit/4d8b603a50aa0f6138b55c71157b9f76e8f00137))


### Refactors

* **forks:** leave single-file size checks to the downloader ([#503](https://github.com/tmac1973/llama-toolchest/issues/503)) ([073b83e](https://github.com/tmac1973/llama-toolchest/commit/073b83e9a89736260bae34ef0c4b917904aeb83d))

## [2.46.4](https://github.com/tmac1973/llama-toolchest/compare/v2.46.3...v2.46.4) (2026-10-31)


### Bug Fixes

* **build:** keep pnpm and ccache state in the data dir when HOME is read-only ([#474](https://github.com/tmac1973/llama-toolchest/issues/474)) ([0ceb2bc](https://github.com/tmac1973/llama-toolchest/commit/0ceb2bcdae527c450f67ac85cb378ff2e56bff21)), closes [#457](https://github.com/tmac1973/llama-toolchest/issues/457)

## [2.46.3](https://github.com/tmac1973/llama-toolchest/compare/v2.46.2...v2.46.3) (2026-10-31)


### Bug Fixes

* **builder:** clone into an empty llama.cpp directory on the first build ([#472](https://github.com/tmac1973/llama-toolchest/issues/472)) ([476a407](https://github.com/tmac1973/llama-toolchest/commit/476a407ad2b511736cf7db379b28913a1c3859ea)), closes [#469](https://github.com/tmac1973/llama-toolchest/issues/469)
* **gen:** refresh other programs' memory before the fit check after a stop ([#473](https://github.com/tmac1973/llama-toolchest/issues/473)) ([f884476](https://github.com/tmac1973/llama-toolchest/commit/f884476b9baa154163b9fac5e1b98f7a42b4ecda))
* **gen:** wait for the stopped backend's memory to fall before the fit check ([#470](https://github.com/tmac1973/llama-toolchest/issues/470)) ([469a0e4](https://github.com/tmac1973/llama-toolchest/commit/469a0e442515ffe1b9affa6350f61ec6701f3200))

## [2.46.2](https://github.com/tmac1973/llama-toolchest/compare/v2.46.1...v2.46.2) (2026-10-30)


### Bug Fixes

* **gen:** measure in the room eviction gives, and hide unreserved instances ([#466](https://github.com/tmac1973/llama-toolchest/issues/466)) ([60778e9](https://github.com/tmac1973/llama-toolchest/commit/60778e9334742cfe3a850f85a47527e83efdbf05))

## [2.46.1](https://github.com/tmac1973/llama-toolchest/compare/v2.46.0...v2.46.1) (2026-10-30)


### Bug Fixes

* **ui:** show the generation settings as soon as generation is turned on ([#464](https://github.com/tmac1973/llama-toolchest/issues/464)) ([9a4c491](https://github.com/tmac1973/llama-toolchest/commit/9a4c4916b7dcdd795affa4817235a9a5ec17930b))

## [2.46.0](https://github.com/tmac1973/llama-toolchest/compare/v2.45.0...v2.46.0) (2026-10-30)


### Features

* **enginenotes:** keep engine events and model usage in engine-notes.json ([#460](https://github.com/tmac1973/llama-toolchest/issues/460)) ([245b5ba](https://github.com/tmac1973/llama-toolchest/commit/245b5ba40de91d6f6feafc97b09e476ebf4115bc))
* **enginenotes:** read model loads, crashes and unloads from the router log ([#458](https://github.com/tmac1973/llama-toolchest/issues/458)) ([196ff6c](https://github.com/tmac1973/llama-toolchest/commit/196ff6c2eb7390bcbdf4922b76ab9fc572f8e39f))
* **server:** record llama-server starts, crashes and model usage in engine notes ([#462](https://github.com/tmac1973/llama-toolchest/issues/462)) ([f904b13](https://github.com/tmac1973/llama-toolchest/commit/f904b1386a2dae8a38e22aa27f04ebfee1f543d0))
* **ui:** let the Server log be resized by dragging its bottom edge ([#454](https://github.com/tmac1973/llama-toolchest/issues/454)) ([082e52e](https://github.com/tmac1973/llama-toolchest/commit/082e52e6d3700deb646c542aee80490f47a7dda5))
* **ui:** show engine notes above the Server log, with a Review dialog ([#463](https://github.com/tmac1973/llama-toolchest/issues/463)) ([e77cc3c](https://github.com/tmac1973/llama-toolchest/commit/e77cc3cca3989052707bed39a7f8f429d934aeab))


### Bug Fixes

* **memreport:** end a load on the instance's model loaded line ([#461](https://github.com/tmac1973/llama-toolchest/issues/461)) ([dac1c0e](https://github.com/tmac1973/llama-toolchest/commit/dac1c0e4c64110ae53b50d177c06b193616233a7))


### Refactors

* **serverlog:** share the llama-server log helpers between benchmark and memreport ([#456](https://github.com/tmac1973/llama-toolchest/issues/456)) ([769cf90](https://github.com/tmac1973/llama-toolchest/commit/769cf904019e6f68de2242e316e63c0f84d66393))

## [2.45.0](https://github.com/tmac1973/llama-toolchest/compare/v2.44.0...v2.45.0) (2026-10-30)


### Features

* **api:** forward llama-server's POST /tts text-to-speech route ([#428](https://github.com/tmac1973/llama-toolchest/issues/428)) ([705785e](https://github.com/tmac1973/llama-toolchest/commit/705785eaf4d15e69ea024358bd844fbac0d5e97e)), closes [#419](https://github.com/tmac1973/llama-toolchest/issues/419)
* **api:** load and hold the model for /v1/realtime voice sessions ([#429](https://github.com/tmac1973/llama-toolchest/issues/429)) ([6579a57](https://github.com/tmac1973/llama-toolchest/commit/6579a57152279dc887eed9d31f9afb8ece0871e5)), closes [#420](https://github.com/tmac1973/llama-toolchest/issues/420)
* **autoconfig:** choose which GPUs Autoconfigure fits a model on ([#449](https://github.com/tmac1973/llama-toolchest/issues/449)) ([a522af3](https://github.com/tmac1973/llama-toolchest/commit/a522af36b467b726dc057d1693cc8b50758cb4c1)), closes [#448](https://github.com/tmac1973/llama-toolchest/issues/448)
* **gen:** add the HunyuanVideo 1.5 catalog sets, and two Measure fixes ([#424](https://github.com/tmac1973/llama-toolchest/issues/424)) ([c9dce95](https://github.com/tmac1973/llama-toolchest/commit/c9dce95056c785d1441afd55cbcf254e4015c98b))
* **gen:** measure video with one sampling step, stop early, show the last video's time ([#414](https://github.com/tmac1973/llama-toolchest/issues/414)) ([106cdfe](https://github.com/tmac1973/llama-toolchest/commit/106cdfef412aaff21d5b16abd2a77a8b99a7c915))
* **gen:** predict what each video size needs, and measure inside a chosen budget ([#427](https://github.com/tmac1973/llama-toolchest/issues/427)) ([e50291f](https://github.com/tmac1973/llama-toolchest/commit/e50291f33618e57e9bfb935111d3fb37a41cd07d))
* **gen:** run catalog sets' text encoders on the CPU and flag out-of-date measurements ([#415](https://github.com/tmac1973/llama-toolchest/issues/415)) ([6bae10b](https://github.com/tmac1973/llama-toolchest/commit/6bae10b7a12e093fed10103e3329a93318a9bacf))
* **models:** detect speech models and report what they read and make ([#436](https://github.com/tmac1973/llama-toolchest/issues/436)) ([85b5bbf](https://github.com/tmac1973/llama-toolchest/commit/85b5bbfc8541759631001e259d924264a609e2d4)), closes [#430](https://github.com/tmac1973/llama-toolchest/issues/430)
* **models:** keep N-gram Cache's learned n-grams between loads ([#438](https://github.com/tmac1973/llama-toolchest/issues/438)) ([4b03c4d](https://github.com/tmac1973/llama-toolchest/commit/4b03c4dd67fdca771f68f57ca7659431975839cc)), closes [#432](https://github.com/tmac1973/llama-toolchest/issues/432)
* **models:** put embedding models on one GPU by default ([#426](https://github.com/tmac1973/llama-toolchest/issues/426)) ([2701db7](https://github.com/tmac1973/llama-toolchest/commit/2701db7c7c3917c30b7eabdc4ae61936567741b8)), closes [#425](https://github.com/tmac1973/llama-toolchest/issues/425)
* **models:** read the reasoning effort levels a template accepts ([#437](https://github.com/tmac1973/llama-toolchest/issues/437)) ([a175fbf](https://github.com/tmac1973/llama-toolchest/commit/a175fbf00537fbee63f60e416095fd2dfdf9252f)), closes [#431](https://github.com/tmac1973/llama-toolchest/issues/431)
* **models:** recognize embedding models from the file and refresh the embedding list ([#423](https://github.com/tmac1973/llama-toolchest/issues/423)) ([bbc54af](https://github.com/tmac1973/llama-toolchest/commit/bbc54afd150729de5b1e4b298fdfe7c446244ba7))
* **models:** update a downloaded model when its repository changes ([#417](https://github.com/tmac1973/llama-toolchest/issues/417)) ([1962790](https://github.com/tmac1973/llama-toolchest/commit/196279074ad407724e0ba5c602568f2c4bbdefa0)), closes [#416](https://github.com/tmac1973/llama-toolchest/issues/416)
* **router:** let the router keep several models loaded by GPU memory ([#439](https://github.com/tmac1973/llama-toolchest/issues/439)) ([479c34c](https://github.com/tmac1973/llama-toolchest/commit/479c34c137703691fdca76cf7fbe571c4f82267e))


### Bug Fixes

* **autotune:** skip tensor split for architectures llama.cpp refuses to split ([#422](https://github.com/tmac1973/llama-toolchest/issues/422)) ([b9cf281](https://github.com/tmac1973/llama-toolchest/commit/b9cf2810e0f186589bebea38430cf30d55d94219))
* **builds:** show a log panel per running build, and the start at once ([#450](https://github.com/tmac1973/llama-toolchest/issues/450)) ([bad8271](https://github.com/tmac1973/llama-toolchest/commit/bad82717e31e5dcd6e862cb3b954929c39ae3c23))
* **gen:** show a running disabled backend on the GPU maps, and let eviction mode set reservations ([#409](https://github.com/tmac1973/llama-toolchest/issues/409)) ([d517956](https://github.com/tmac1973/llama-toolchest/commit/d5179566be0ae3d8bbaa5c962c965af1f7f7f8e8))
* **gen:** tell a crash in sd.cpp's small-piece decode from running out of memory, and add the A4000 results ([#435](https://github.com/tmac1973/llama-toolchest/issues/435)) ([ae0c100](https://github.com/tmac1973/llama-toolchest/commit/ae0c100fbdca55cd228e051d75eedd8a80fe57a5))
* **ui:** keep model config selects narrow enough for their option lists ([#411](https://github.com/tmac1973/llama-toolchest/issues/411)) ([ebe51c6](https://github.com/tmac1973/llama-toolchest/commit/ebe51c681b11510055cb4bae4c1ec39489318f89))
* **ui:** stop the GPU reservation note overlapping its label in Autoconfigure ([#451](https://github.com/tmac1973/llama-toolchest/issues/451)) ([b1005ac](https://github.com/tmac1973/llama-toolchest/commit/b1005acff0a8e3e7fc5bc0aa574a8d0de737072b))

## [2.44.0](https://github.com/tmac1973/llama-toolchest/compare/v2.43.0...v2.44.0) (2026-10-28)


### Features

* **api:** add a kind filter to /v1/models and point each model field to it ([#390](https://github.com/tmac1973/llama-toolchest/issues/390)) ([9bd58dc](https://github.com/tmac1973/llama-toolchest/commit/9bd58dc997667b262ee6fa3f73d90fa98955ee5d))
* **download:** start every model download from the Download Models tab ([#380](https://github.com/tmac1973/llama-toolchest/issues/380)) ([fee5324](https://github.com/tmac1973/llama-toolchest/commit/fee5324bbc0379dd4285f3d1f9e17358b6c8dd49))
* **generation:** add a video job API with a waiting route ([#364](https://github.com/tmac1973/llama-toolchest/issues/364)) ([4ee04a1](https://github.com/tmac1973/llama-toolchest/commit/4ee04a14d765c070bd62e3e66c6e3efbf578b11b))
* **generation:** add Chroma1-Flash, a faster Chroma set ([#355](https://github.com/tmac1973/llama-toolchest/issues/355)) ([9322eb6](https://github.com/tmac1973/llama-toolchest/commit/9322eb677ec523f2176b6d567e46bf71e1198df6))
* **generation:** add the LTX-2.3 distilled video set with sound (Phase 07) ([#378](https://github.com/tmac1973/llama-toolchest/issues/378)) ([eb74969](https://github.com/tmac1973/llama-toolchest/commit/eb74969b56b0199deaa3919424143d97b956714d))
* **generation:** add the video kind, video recipes and the Wan2.2 TI2V 5B set ([#362](https://github.com/tmac1973/llama-toolchest/issues/362)) ([01410ce](https://github.com/tmac1973/llama-toolchest/commit/01410ceb7481e203acf73a4c52e02a2da6e280b3))
* **generation:** add the Wan2.2 I2V A14B Lightning video set ([#374](https://github.com/tmac1973/llama-toolchest/issues/374)) ([d2e4ca2](https://github.com/tmac1973/llama-toolchest/commit/d2e4ca24026a78c2592567174a838cac576e1244))
* **generation:** add the Wan2.2 I2V A14B video set ([#371](https://github.com/tmac1973/llama-toolchest/issues/371)) ([b13b0b1](https://github.com/tmac1973/llama-toolchest/commit/b13b0b1cea1d5a9b208138f9138660116a98e82c))
* **generation:** add Z-Image Turbo, FLUX.3 Image Klein, Chroma1-HD and Qwen-Image-Edit 2511 sets ([e345cb5](https://github.com/tmac1973/llama-toolchest/commit/e345cb54836277e8ba4e5d9de3850aca95069b11))
* **generation:** keep an LLM's prompt cache across an eviction unload ([e345cb5](https://github.com/tmac1973/llama-toolchest/commit/e345cb54836277e8ba4e5d9de3850aca95069b11))
* **generation:** keep generation model files in the models directory ([#356](https://github.com/tmac1973/llama-toolchest/issues/356)) ([710d5fd](https://github.com/tmac1973/llama-toolchest/commit/710d5fd0ccf39aee36ab67a352bd788e72eec7b4))
* **generation:** list, keep across restarts and delete generation jobs ([#372](https://github.com/tmac1973/llama-toolchest/issues/372)) ([1413dff](https://github.com/tmac1973/llama-toolchest/commit/1413dffc46551bff25fdd7b387f684dc779407f3))
* **generation:** lock an instance so eviction never stops it, and stop only what is needed ([#360](https://github.com/tmac1973/llama-toolchest/issues/360)) ([10d2692](https://github.com/tmac1973/llama-toolchest/commit/10d269219f1168ad6f22a17f9be509db09b1f60e))
* **generation:** measure edit-capable sets with an edit too ([#358](https://github.com/tmac1973/llama-toolchest/issues/358)) ([1d4248d](https://github.com/tmac1973/llama-toolchest/commit/1d4248dd86340c72015132181c83b046dd887bc4))
* **generation:** measure video sets at a chosen size and refuse larger requests ([#370](https://github.com/tmac1973/llama-toolchest/issues/370)) ([139db33](https://github.com/tmac1973/llama-toolchest/commit/139db33e26a90395e6cc0cd0ff8b7c2c532dba46))
* **generation:** measure video sets with a test video through sd-server's video API ([#363](https://github.com/tmac1973/llama-toolchest/issues/363)) ([2d1fc00](https://github.com/tmac1973/llama-toolchest/commit/2d1fc009a4988efa98c4ea5205a97c547032d9d2))
* **generation:** offer to measure an unmeasured instance when Start is pressed ([#353](https://github.com/tmac1973/llama-toolchest/issues/353)) ([1dfd0a0](https://github.com/tmac1973/llama-toolchest/commit/1dfd0a096d352cecf9cdf262a8fc5217262ff2e9))
* **generation:** optional eviction between LLMs and generation backends ([#345](https://github.com/tmac1973/llama-toolchest/issues/345)) ([b159d83](https://github.com/tmac1973/llama-toolchest/commit/b159d834446e02c00dbe68f2e23f466c0dc1a485))
* **generation:** show a starting phase while a job's backend starts ([#349](https://github.com/tmac1973/llama-toolchest/issues/349)) ([b1432fe](https://github.com/tmac1973/llama-toolchest/commit/b1432fe17a878a245ca8db4141130b2921ea5fbe))
* **gen:** New instance on the Models page, and a configurable port count ([#398](https://github.com/tmac1973/llama-toolchest/issues/398)) ([845a4a1](https://github.com/tmac1973/llama-toolchest/commit/845a4a18213de902b0d1143e234d729bea53b9f2)), closes [#397](https://github.com/tmac1973/llama-toolchest/issues/397)
* **music:** add ACE-Step 1.5 XL base, the set that changes instruments ([#350](https://github.com/tmac1973/llama-toolchest/issues/350)) ([064724a](https://github.com/tmac1973/llama-toolchest/commit/064724ae648d526ddb53c344c4c6b6bfc0e58de9))
* **music:** cover, repaint/extend and stems from uploaded audio ([#348](https://github.com/tmac1973/llama-toolchest/issues/348)) ([cfbb2f1](https://github.com/tmac1973/llama-toolchest/commit/cfbb2f1165d1895e8e497beb826b1b275e837578))
* **ui:** show what is on each GPU now in the sidebar ([#343](https://github.com/tmac1973/llama-toolchest/issues/343)) ([f5ac912](https://github.com/tmac1973/llama-toolchest/commit/f5ac912f7b32056b2a6982a067eaad7b784ec972))


### Bug Fixes

* **api:** finish reading runtime settings under cfgMu; mark the [#393](https://github.com/tmac1973/llama-toolchest/issues/393) audit item decided ([#395](https://github.com/tmac1973/llama-toolchest/issues/395)) ([3a2ec21](https://github.com/tmac1973/llama-toolchest/commit/3a2ec21e0f2636ed160f6226ac9b7f9b7d4312a4))
* **api:** read settings that change at runtime under cfgMu ([#394](https://github.com/tmac1973/llama-toolchest/issues/394)) ([b71853a](https://github.com/tmac1973/llama-toolchest/commit/b71853aa13530acb74ccda3b72aee37fe522678d)), closes [#392](https://github.com/tmac1973/llama-toolchest/issues/392)
* **autoconfig:** keep the helper and plans off GPUs with no room left ([#396](https://github.com/tmac1973/llama-toolchest/issues/396)) ([2b7eb89](https://github.com/tmac1973/llama-toolchest/commit/2b7eb8968550d4d1c69068c84607dbc9f470e020))
* **autoconfig:** use the whole GPUs for a model that does not fit beside evictable backends ([#403](https://github.com/tmac1973/llama-toolchest/issues/403)) ([4cbe10c](https://github.com/tmac1973/llama-toolchest/commit/4cbe10c2fd223f6e380f178c7e151b674c99534a))
* **benchmark:** keep GPUs for the whole run and fail hung requests fast ([#400](https://github.com/tmac1973/llama-toolchest/issues/400)) ([4c616fd](https://github.com/tmac1973/llama-toolchest/commit/4c616fdc1c7139e255edd9a474d2db8311c22fba))
* **builder:** build the fetched tip when the ref is a branch name ([#401](https://github.com/tmac1973/llama-toolchest/issues/401)) ([438af45](https://github.com/tmac1973/llama-toolchest/commit/438af45ff230fbcc1fce8161534e8df14d54a35c))
* **builds:** build stable-diffusion.cpp with CUDA graphs on by default ([#377](https://github.com/tmac1973/llama-toolchest/issues/377)) ([248d720](https://github.com/tmac1973/llama-toolchest/commit/248d7201fd2494135e429f6851a9b543ebedef05))
* check the write and form errors that were ignored (code audit step 1) ([#383](https://github.com/tmac1973/llama-toolchest/issues/383)) ([e46adcb](https://github.com/tmac1973/llama-toolchest/commit/e46adcb70e71099394360ac6ffbc0b8da4d9aef3))
* **generation:** finish a set whose shared file another set is downloading ([#354](https://github.com/tmac1973/llama-toolchest/issues/354)) ([98175ee](https://github.com/tmac1973/llama-toolchest/commit/98175eea0eff91d6a86ce267d1e2a61e5237e85c))
* **generation:** hand out copies of model sets and instances from the store ([#357](https://github.com/tmac1973/llama-toolchest/issues/357)) ([9cee3df](https://github.com/tmac1973/llama-toolchest/commit/9cee3df7c6dd56a468903b1893a598c7afe52d8b))
* **generation:** leave slack under a capped reservation; report a backend crash in Measure ([#375](https://github.com/tmac1973/llama-toolchest/issues/375)) ([3eab16a](https://github.com/tmac1973/llama-toolchest/commit/3eab16a19bea1833a00c103040c3361861aef368))
* **generation:** report the video size sd-server makes ([#379](https://github.com/tmac1973/llama-toolchest/issues/379)) ([3b443a7](https://github.com/tmac1973/llama-toolchest/commit/3b443a76efd948013d9fb4b58abe190699b5ea25))
* **generation:** show a disabled backend's state as disabled, not stopped ([#369](https://github.com/tmac1973/llama-toolchest/issues/369)) ([c7493d0](https://github.com/tmac1973/llama-toolchest/commit/c7493d09e9c20eb47379e6d56a5be71c76af038b))
* **generation:** start a stopped backend for a job with eviction off ([#381](https://github.com/tmac1973/llama-toolchest/issues/381)) ([91855b0](https://github.com/tmac1973/llama-toolchest/commit/91855b0ac4068ea25e928f0ca0c1e6e437c35aaa))
* **gen:** stop the router reloading an evicted LLM behind the room checks ([#404](https://github.com/tmac1973/llama-toolchest/issues/404)) ([c80efbc](https://github.com/tmac1973/llama-toolchest/commit/c80efbcaf7773b8f08688d5edb7003846d4b8a61))
* **gen:** the Start button evicts what is in a backend's way, as a job does ([#406](https://github.com/tmac1973/llama-toolchest/issues/406)) ([fcf5b3e](https://github.com/tmac1973/llama-toolchest/commit/fcf5b3e37937b2b17c67d3f57ef0e7d73d5bc38f))
* **security:** refuse cross-site requests and mask secret env values (code audit step 4) ([#387](https://github.com/tmac1973/llama-toolchest/issues/387)) ([f2919e7](https://github.com/tmac1973/llama-toolchest/commit/f2919e7fa0c2326edb2d6b035e68830e64cb38b4))
* **ui:** show an LLM that is still loading apart on the sidebar's GPU map ([#405](https://github.com/tmac1973/llama-toolchest/issues/405)) ([ef61c57](https://github.com/tmac1973/llama-toolchest/commit/ef61c57e6666663701dd2eff396e83d4b710b305))
* **ui:** stop live streams from using up the browser's connections ([#402](https://github.com/tmac1973/llama-toolchest/issues/402)) ([739a33a](https://github.com/tmac1973/llama-toolchest/commit/739a33aa18b8be184dd6f399526a97a10b28705f))


### Refactors

* add shared helpers for errors, env and backend URLs (code audit step 2) ([#384](https://github.com/tmac1973/llama-toolchest/issues/384)) ([a5e654b](https://github.com/tmac1973/llama-toolchest/commit/a5e654b95cbcb4e2440c83b5deb47195c2373115))
* **generation:** share the image, video and music job code (code audit step 3) ([#385](https://github.com/tmac1973/llama-toolchest/issues/385)) ([81e5e47](https://github.com/tmac1973/llama-toolchest/commit/81e5e478ff3ee50f26c36f965a3ec83fd9104fa5))

## [2.43.0](https://github.com/tmac1973/llama-toolchest/compare/v2.42.1...v2.43.0) (2026-10-25)


### Features

* **api:** add music job API with ACE-Step compatible routes ([#315](https://github.com/tmac1973/llama-toolchest/issues/315)) ([1a5b7b1](https://github.com/tmac1973/llama-toolchest/commit/1a5b7b138723a42de71fd4e79fc3bc3bb3c0c9ee))
* **api:** add per-GPU generation queue and OpenAI image routes ([#314](https://github.com/tmac1973/llama-toolchest/issues/314)) ([2acf759](https://github.com/tmac1973/llama-toolchest/commit/2acf759f5a31b8d33e420db971d97d15064cac0c))
* **autotune:** let a faster setting within the margin of error be used anyway ([#321](https://github.com/tmac1973/llama-toolchest/issues/321)) ([5424783](https://github.com/tmac1973/llama-toolchest/commit/5424783c6a453499069333f5084af3f62f49dc4e))
* **builder:** build stable-diffusion.cpp and acestep.cpp alongside llama.cpp ([#310](https://github.com/tmac1973/llama-toolchest/issues/310)) ([d6dbbad](https://github.com/tmac1973/llama-toolchest/commit/d6dbbad90ad273b0148215c1de39b1db0719903d))
* **config:** add generation backend switch, port range and store ([#309](https://github.com/tmac1973/llama-toolchest/issues/309)) ([4f3c3fb](https://github.com/tmac1973/llama-toolchest/commit/4f3c3fb88f72b7276589f7faa1300c4a392cd8e2))
* **config:** always show shared context fields and report per-conversation context on /v1/models ([#304](https://github.com/tmac1973/llama-toolchest/issues/304)) ([691c941](https://github.com/tmac1973/llama-toolchest/commit/691c941e28b7bc7aafa53fe09ec80671691c839f))
* **deploy:** publish generation web UI ports and add pnpm to images ([#317](https://github.com/tmac1973/llama-toolchest/issues/317)) ([c7a0948](https://github.com/tmac1973/llama-toolchest/commit/c7a0948801f4ab11d9de65b2a5725284c4d7c760))
* **download:** say in the Fit and VRAM Est. tooltips what is reserved for generation backends ([#337](https://github.com/tmac1973/llama-toolchest/issues/337)) ([a3c0d58](https://github.com/tmac1973/llama-toolchest/commit/a3c0d5885680cb3f376a739cf89a5d10fe1fae10))
* **generation:** add model set catalog, downloads and custom sets ([#311](https://github.com/tmac1973/llama-toolchest/issues/311)) ([d3ed9e6](https://github.com/tmac1973/llama-toolchest/commit/d3ed9e6fd4c2812a7fa99d4505fe07c18d32778f))
* **generation:** async image jobs, job phases and meta.api for clients ([#332](https://github.com/tmac1973/llama-toolchest/issues/332)) ([4e8b20a](https://github.com/tmac1973/llama-toolchest/commit/4e8b20af9f3a8f792a3744e31c0ebfaa108f689c))
* **generation:** launch and supervise sd-server and ace-server instances ([#312](https://github.com/tmac1973/llama-toolchest/issues/312)) ([2ff9346](https://github.com/tmac1973/llama-toolchest/commit/2ff9346fb9ae60b1c8189ca343707b828caae63c))
* **generation:** reserve VRAM per backend instance and plan LLM fit around it ([#313](https://github.com/tmac1973/llama-toolchest/issues/313)) ([bb1c1a5](https://github.com/tmac1973/llama-toolchest/commit/bb1c1a5f5970ced576d1cfd37f93d83876f416ce))
* **generation:** say why an instance has no web UI link ([#328](https://github.com/tmac1973/llama-toolchest/issues/328)) ([f7f74b5](https://github.com/tmac1973/llama-toolchest/commit/f7f74b5d38ed49dda4acca896a7d914b4f894411))
* **models:** show the balanced GPU split in the Configure panel ([#340](https://github.com/tmac1973/llama-toolchest/issues/340)) ([4ba5495](https://github.com/tmac1973/llama-toolchest/commit/4ba54950aae216c3abbcd95ceb7c3e09c319bb3e))
* **setup:** offer a full rebuild when quick finds the release changes the image ([#331](https://github.com/tmac1973/llama-toolchest/issues/331)) ([b42067d](https://github.com/tmac1973/llama-toolchest/commit/b42067d7feab9753d2a879df00eb2e26d988f48d))
* **ui:** show generation queue, web UI links and help ([#316](https://github.com/tmac1973/llama-toolchest/issues/316)) ([76abf5f](https://github.com/tmac1973/llama-toolchest/commit/76abf5f5c04388883fa158eecc36250abfedcfc1))


### Bug Fixes

* **api:** report the external URL as the settings proxy endpoint ([#308](https://github.com/tmac1973/llama-toolchest/issues/308)) ([e11daa3](https://github.com/tmac1973/llama-toolchest/commit/e11daa3f685f13770b35e8602f3c51e8fe6ca779))
* **autotune:** explain the margin of error when a faster setting is not used ([#320](https://github.com/tmac1973/llama-toolchest/issues/320)) ([3ee263d](https://github.com/tmac1973/llama-toolchest/commit/3ee263dd447402b623fbc93f0395cf7af1277ffa))
* **autotune:** only use a draft head made for the model being tuned ([#342](https://github.com/tmac1973/llama-toolchest/issues/342)) ([bfacadd](https://github.com/tmac1973/llama-toolchest/commit/bfacaddfdb73f2e606d7744d4fca657e3f0e7e73))
* **benchmarks:** keep the scroll position when a finished cell re-renders the job list ([#341](https://github.com/tmac1973/llama-toolchest/issues/341)) ([dc64373](https://github.com/tmac1973/llama-toolchest/commit/dc643730bf5625dbf8048978d3e7702e3dc5bb95))
* **builds:** offer sd.cpp and acestep.cpp only the build options they use ([#325](https://github.com/tmac1973/llama-toolchest/issues/325)) ([9b162bb](https://github.com/tmac1973/llama-toolchest/commit/9b162bb1cf039eb7a379dffbab6b2f9d0ebfaf6c))
* **builds:** word the shared GPU options for every project ([#329](https://github.com/tmac1973/llama-toolchest/issues/329)) ([ea775e8](https://github.com/tmac1973/llama-toolchest/commit/ea775e8f6a4ebcb8bb4d402d5a196578d47e914d))
* **config:** keep environment overrides out of the saved config file ([#322](https://github.com/tmac1973/llama-toolchest/issues/322)) ([92351e4](https://github.com/tmac1973/llama-toolchest/commit/92351e478fa229bcb0151c1031b6ceab6ef83863))
* container install fixes for SELinux, custom Caddy ports, old config name and the chat link port ([#318](https://github.com/tmac1973/llama-toolchest/issues/318)) ([c38e6d5](https://github.com/tmac1973/llama-toolchest/commit/c38e6d5379c13548c4175eca34145096ec27084b))
* **docker:** refresh package lists before installing the release package ([#335](https://github.com/tmac1973/llama-toolchest/issues/335)) ([a5c2e0d](https://github.com/tmac1973/llama-toolchest/commit/a5c2e0dc4238223dfd8779f85596f00f7829a735))
* **generation:** check reservations on every LLM load and let LLM measurements take turns with generation jobs ([#327](https://github.com/tmac1973/llama-toolchest/issues/327)) ([30c381f](https://github.com/tmac1973/llama-toolchest/commit/30c381f5e8b38c9ea6be20d27b882e2573a257ba))
* **generation:** show measurement results, edit instances, run Ming-Image's text model on the CPU ([#324](https://github.com/tmac1973/llama-toolchest/issues/324)) ([6f9ae1e](https://github.com/tmac1973/llama-toolchest/commit/6f9ae1e5c290d8e4329cfabfd0b9c13680819b1d))
* **generation:** start auto-start instances when generation is switched on ([#338](https://github.com/tmac1973/llama-toolchest/issues/338)) ([7154fab](https://github.com/tmac1973/llama-toolchest/commit/7154fab467971ccfa5caa310d4e68f7dad7d80c4))
* **models:** keep the scroll position when a restart re-renders the model lists ([#339](https://github.com/tmac1973/llama-toolchest/issues/339)) ([1ef5d24](https://github.com/tmac1973/llama-toolchest/commit/1ef5d24dd712a8850a35992f8d34447637366a60))
* **planner:** plan replacing loads on the cards as they were with nothing loaded ([#333](https://github.com/tmac1973/llama-toolchest/issues/333)) ([967983c](https://github.com/tmac1973/llama-toolchest/commit/967983c195618fc448cdea7d8898539a9cae200c))
* **planner:** split models by each card's room beside generation reservations ([#330](https://github.com/tmac1973/llama-toolchest/issues/330)) ([89359ae](https://github.com/tmac1973/llama-toolchest/commit/89359ae87e75a0dd6cfd865ff24d39e78d031771))
* **ui:** give each GPU map reservation its own color ([#326](https://github.com/tmac1973/llama-toolchest/issues/326)) ([b9750c7](https://github.com/tmac1973/llama-toolchest/commit/b9750c74be3e4d52e0dadc8f5a9836cdbb362368))
* **ui:** use the full page width and show the build project as radio buttons ([#323](https://github.com/tmac1973/llama-toolchest/issues/323)) ([0f5f673](https://github.com/tmac1973/llama-toolchest/commit/0f5f6730c8f1d1635ca754bc2eb79b9f4107f3c4))
* **vram:** count a hybrid model's recurrent state once per conversation ([#336](https://github.com/tmac1973/llama-toolchest/issues/336)) ([52ac667](https://github.com/tmac1973/llama-toolchest/commit/52ac667817b52abd8b5e63e23f214845c82eefba))


### Refactors

* **process:** extract a generic supervisor from the router manager ([#307](https://github.com/tmac1973/llama-toolchest/issues/307)) ([d2472b9](https://github.com/tmac1973/llama-toolchest/commit/d2472b920f175330f68e0dcac61cf5cedcec26f1))

## [2.42.1](https://github.com/tmac1973/llama-toolchest/compare/v2.42.0...v2.42.1) (2026-10-16)


### Bug Fixes

* **autoconfig:** plan built-in MTP with its draft defaults ([#302](https://github.com/tmac1973/llama-toolchest/issues/302)) ([036b933](https://github.com/tmac1973/llama-toolchest/commit/036b93325763225d99750bd276217b0245fedf23))

## [2.42.0](https://github.com/tmac1973/llama-toolchest/compare/v2.41.1...v2.42.0) (2026-10-15)


### Features

* **autotune:** show what the profile measured when it is already the fastest ([#300](https://github.com/tmac1973/llama-toolchest/issues/300)) ([4ac952e](https://github.com/tmac1973/llama-toolchest/commit/4ac952e14ff0d5f1633eb69ad44842229cf46a1d))

## [2.41.1](https://github.com/tmac1973/llama-toolchest/compare/v2.41.0...v2.41.1) (2026-10-15)


### Bug Fixes

* **autotune:** a stage job stopped from outside leaves the run stopped and resumable ([#296](https://github.com/tmac1973/llama-toolchest/issues/296)) ([000dcc6](https://github.com/tmac1973/llama-toolchest/commit/000dcc6e0ff51c5d8551058dc3b545d441e86d0f))
* **models:** count built-in MTP layers only when the file carries their tensors ([#299](https://github.com/tmac1973/llama-toolchest/issues/299)) ([1f5e0f5](https://github.com/tmac1973/llama-toolchest/commit/1f5e0f595a26fd1d1b436c5a682f691a731822bb))
* **ui:** carry a running job's selections across its refresh without hx-preserve ([#298](https://github.com/tmac1973/llama-toolchest/issues/298)) ([12e3b5a](https://github.com/tmac1973/llama-toolchest/commit/12e3b5a033b2438619e04fb0692af943e8b6701d))

## [2.41.0](https://github.com/tmac1973/llama-toolchest/compare/v2.40.1...v2.41.0) (2026-10-15)


### Features

* **autotune:** measure placement in a stage of its own, and offer a quick run ([#294](https://github.com/tmac1973/llama-toolchest/issues/294)) ([7084f96](https://github.com/tmac1973/llama-toolchest/commit/7084f963086d6633d018779cef8c58e2d38e8c66))


### Bug Fixes

* **autotune:** estimate a run from this machine's measured cell times, and count the draft-settings stage ([#292](https://github.com/tmac1973/llama-toolchest/issues/292)) ([395ef04](https://github.com/tmac1973/llama-toolchest/commit/395ef04b52895bb9b05fc93ff4b331ca28948f6f))
* **ui:** keep the page still when a polling swap moves a focused preserved element ([#295](https://github.com/tmac1973/llama-toolchest/issues/295)) ([2efd123](https://github.com/tmac1973/llama-toolchest/commit/2efd123c07ee992e768047a9ac2ccefae2b39b70))

## [2.40.1](https://github.com/tmac1973/llama-toolchest/compare/v2.40.0...v2.40.1) (2026-10-15)


### Bug Fixes

* keep draft heads out of what is served, and reword the MTP note when the card's method wins ([#290](https://github.com/tmac1973/llama-toolchest/issues/290)) ([4608e85](https://github.com/tmac1973/llama-toolchest/commit/4608e85eb44e18e44b737b479650d76a24d97d45))

## [2.40.0](https://github.com/tmac1973/llama-toolchest/compare/v2.39.1...v2.40.0) (2026-10-15)


### Features

* **autoconfig:** find a converted draft head to download, by the card's name for it or by searching ([#288](https://github.com/tmac1973/llama-toolchest/issues/288)) ([54c2cc9](https://github.com/tmac1973/llama-toolchest/commit/54c2cc9b43b8d67afc7c3ec0a6364be541dedb06))

## [2.39.1](https://github.com/tmac1973/llama-toolchest/compare/v2.39.0...v2.39.1) (2026-10-15)


### Bug Fixes

* **autoconfig:** turn off a draft file that cannot serve its draft method ([#286](https://github.com/tmac1973/llama-toolchest/issues/286)) ([3850018](https://github.com/tmac1973/llama-toolchest/commit/3850018a585f64fbc0e3418018fbe21ec919b000))

## [2.39.0](https://github.com/tmac1973/llama-toolchest/compare/v2.38.0...v2.39.0) (2026-10-15)


### Features

* **autoconfig:** give the drafter a small micro-batch when that is what makes a plan fit ([#282](https://github.com/tmac1973/llama-toolchest/issues/282)) ([c0ebf89](https://github.com/tmac1973/llama-toolchest/commit/c0ebf89e529e4bdc923f1ee262cae04ff7743e59))
* **memreport:** read the MoE cache line into the memory report ([#285](https://github.com/tmac1973/llama-toolchest/issues/285)) ([67b980d](https://github.com/tmac1973/llama-toolchest/commit/67b980d49665f03cc9f65383de360a84c3ae0455))


### Bug Fixes

* **setup:** label port 3000 as the UI and API, and 8080 as llama.cpp's chat UI ([#284](https://github.com/tmac1973/llama-toolchest/issues/284)) ([33b85c8](https://github.com/tmac1973/llama-toolchest/commit/33b85c814e061b30053d079fce26f00599e672d8))

## [2.38.0](https://github.com/tmac1973/llama-toolchest/compare/v2.37.1...v2.38.0) (2026-10-15)


### Features

* **moe:** add the MoE expert cache (--moe-cache-mib), with an Autotune stage to size it ([#280](https://github.com/tmac1973/llama-toolchest/issues/280)) ([3775ac9](https://github.com/tmac1973/llama-toolchest/commit/3775ac9a905aa7386c2abb269fc326a193aa92f9))
* **spec:** add draft sampling (--spec-draft-sampling) and the draft micro-batch (--spec-draft-n-ubatch) ([#281](https://github.com/tmac1973/llama-toolchest/issues/281)) ([4ea849f](https://github.com/tmac1973/llama-toolchest/commit/4ea849fe80c61d3c3f44e501f42ffb1e09665e05))
* **spec:** recognise LiliCorr draft heads, and match heads by their metadata ([#278](https://github.com/tmac1973/llama-toolchest/issues/278)) ([44049ca](https://github.com/tmac1973/llama-toolchest/commit/44049ca42359c8d336550630dc9093539e71c909))


### Bug Fixes

* **autoconfig:** only propose a draft head whose file is named for the method ([#276](https://github.com/tmac1973/llama-toolchest/issues/276)) ([8ee7c18](https://github.com/tmac1973/llama-toolchest/commit/8ee7c1872e898df909a8fc50fd83fb99cd43eaf6))
* **memreport:** see the router's prefixed ready line, so a load's end is recorded ([#279](https://github.com/tmac1973/llama-toolchest/issues/279)) ([bd79527](https://github.com/tmac1973/llama-toolchest/commit/bd79527adc1cfb38e52b17155032d4e5dfb3a77c))

## [2.37.1](https://github.com/tmac1973/llama-toolchest/compare/v2.37.0...v2.37.1) (2026-10-15)


### Bug Fixes

* **autotune:** show per-workload speeds and stop one fast repeat deciding the winner ([#274](https://github.com/tmac1973/llama-toolchest/issues/274)) ([f689365](https://github.com/tmac1973/llama-toolchest/commit/f6893656bfe5831217c3dbadf59cbe1ff1b933a7))

## [2.37.0](https://github.com/tmac1973/llama-toolchest/compare/v2.36.0...v2.37.0) (2026-10-15)


### Features

* **api:** report engine in service status ([#272](https://github.com/tmac1973/llama-toolchest/issues/272)) ([1e87905](https://github.com/tmac1973/llama-toolchest/commit/1e879053cefab8dfd6a75509c55ca8eb14ac93c0))

## [2.36.0](https://github.com/tmac1973/llama-toolchest/compare/v2.35.1...v2.36.0) (2026-10-09)


### Features

* download coding agent configs from the Server tab ([#270](https://github.com/tmac1973/llama-toolchest/issues/270)) ([1b66ae4](https://github.com/tmac1973/llama-toolchest/commit/1b66ae400d86fbd6ccbf5b0d5386660e9a40b787))
* ROCm 10.1 on host installs, and builds on hosts with several ROCm installs ([#267](https://github.com/tmac1973/llama-toolchest/issues/267)) ([97871fe](https://github.com/tmac1973/llama-toolchest/commit/97871fe6604a59fa6d8bddfed59e54dab21dcb2b))


### Bug Fixes

* "latest" built an upstream backup tag instead of the newest nightly ([#266](https://github.com/tmac1973/llama-toolchest/issues/266)) ([ebdcb4a](https://github.com/tmac1973/llama-toolchest/commit/ebdcb4a8e7451dde94302eeca78559569296d8de))
* Models and Server page UI glitches ([#264](https://github.com/tmac1973/llama-toolchest/issues/264)) ([4a6547a](https://github.com/tmac1973/llama-toolchest/commit/4a6547ac1c428ad559a6b9d9b18a5a1ed5df7316))
* **setup:** offer AMD's ROCm repo on RHEL-family host installs ([#269](https://github.com/tmac1973/llama-toolchest/issues/269)) ([60b76ba](https://github.com/tmac1973/llama-toolchest/commit/60b76bab577cf204d0b092fa4c568419606c4512))
* **setup:** offer to enable CRB for ninja-build on RHEL-family host installs ([#268](https://github.com/tmac1973/llama-toolchest/issues/268)) ([226dfe2](https://github.com/tmac1973/llama-toolchest/commit/226dfe2b583e75cbea99091a811c1e24398c4371))


### Refactors

* **setup:** drop the duplicate host_dnf_pkg_available ([#271](https://github.com/tmac1973/llama-toolchest/issues/271)) ([dadb7b2](https://github.com/tmac1973/llama-toolchest/commit/dadb7b2f9b50c5e7c3d039ffba8b32238e615e6b))

## [2.35.1](https://github.com/tmac1973/llama-toolchest/compare/v2.35.0...v2.35.1) (2026-10-06)


### Bug Fixes

* saving the Configure form switched Autotune's tensor split back to layer ([#260](https://github.com/tmac1973/llama-toolchest/issues/260)) ([78a2c29](https://github.com/tmac1973/llama-toolchest/commit/78a2c295f6cd13e9798a1f641988a1ffd4d5cb2f))

## [2.35.0](https://github.com/tmac1973/llama-toolchest/compare/v2.34.10...v2.35.0) (2026-10-06)


### Features

* restart the server from the Models tab ([#258](https://github.com/tmac1973/llama-toolchest/issues/258)) ([793e96a](https://github.com/tmac1973/llama-toolchest/commit/793e96a1efefeb3bd332e9ab8e332d61f9662fbf))


### Bug Fixes

* Configure form stopped saving when Top P came from the model file ([#257](https://github.com/tmac1973/llama-toolchest/issues/257)) ([19852ff](https://github.com/tmac1973/llama-toolchest/commit/19852ff34581afe87ba3af665e4bfdd8178be058))

## [2.34.10](https://github.com/tmac1973/llama-toolchest/compare/v2.34.9...v2.34.10) (2026-10-06)


### Bug Fixes

* code audit stage 6a — registry returns copies; Settings can remove a token ([#254](https://github.com/tmac1973/llama-toolchest/issues/254)) ([c852d6d](https://github.com/tmac1973/llama-toolchest/commit/c852d6d180609cd670746b1dbe2594681c0e4ef1))
* code audit stage 6b — templates, installer tests, tidy-up, and the bugs they found ([#255](https://github.com/tmac1973/llama-toolchest/issues/255)) ([797f56d](https://github.com/tmac1973/llama-toolchest/commit/797f56d3736f5927e22b35b89cb81f042cc78370))

## [2.34.9](https://github.com/tmac1973/llama-toolchest/compare/v2.34.8...v2.34.9) (2026-10-06)


### Bug Fixes

* **deps:** code audit stage 5 — htmx 2.0.11, Pico 2.1.1, Debian 13 CPU image ([#252](https://github.com/tmac1973/llama-toolchest/issues/252)) ([cac8c94](https://github.com/tmac1973/llama-toolchest/commit/cac8c940a76a8e878ce073caee9a6dbfbaa761ce))

## [2.34.8](https://github.com/tmac1973/llama-toolchest/compare/v2.34.7...v2.34.8) (2026-10-05)


### Bug Fixes

* /v1/models/{name} hides what the list hides; partial GGUF reads are retried ([#250](https://github.com/tmac1973/llama-toolchest/issues/250)) ([70b0217](https://github.com/tmac1973/llama-toolchest/commit/70b02176c2c786f425340acefab116b5f5ca050f))

## [2.34.7](https://github.com/tmac1973/llama-toolchest/compare/v2.34.6...v2.34.7) (2026-10-05)


### Bug Fixes

* code audit stage 4b — missing tests, and the bugs they found ([#248](https://github.com/tmac1973/llama-toolchest/issues/248)) ([9fe589e](https://github.com/tmac1973/llama-toolchest/commit/9fe589ed367029af63bf1134704c2d0dba235409))

## [2.34.6](https://github.com/tmac1973/llama-toolchest/compare/v2.34.5...v2.34.6) (2026-10-05)


### Bug Fixes

* code audit stage 3 — failed actions show their reason ([#245](https://github.com/tmac1973/llama-toolchest/issues/245)) ([5a36968](https://github.com/tmac1973/llama-toolchest/commit/5a369680fc3e5c614bb0843a635e3a30df120b1d))

## [2.34.5](https://github.com/tmac1973/llama-toolchest/compare/v2.34.4...v2.34.5) (2026-10-05)


### Bug Fixes

* code audit stage 2 — shared helpers and secret redaction ([#243](https://github.com/tmac1973/llama-toolchest/issues/243)) ([13fde56](https://github.com/tmac1973/llama-toolchest/commit/13fde56c524d5f946914d4af9506a700bc43b153))

## [2.34.4](https://github.com/tmac1973/llama-toolchest/compare/v2.34.3...v2.34.4) (2026-10-05)


### Bug Fixes

* a pinned LT_VERSION does not wait for release files ([#240](https://github.com/tmac1973/llama-toolchest/issues/240)) ([8c4491f](https://github.com/tmac1973/llama-toolchest/commit/8c4491f929d70dbded2ee3f265e7376332ae756f))
* code audit stage 1 — security and correctness quick wins ([#242](https://github.com/tmac1973/llama-toolchest/issues/242)) ([12769af](https://github.com/tmac1973/llama-toolchest/commit/12769afeb10b1f9695a59a91084feaa7992ffdd8))

## [2.34.3](https://github.com/tmac1973/llama-toolchest/compare/v2.34.2...v2.34.3) (2026-10-05)


### Bug Fixes

* setup.sh waits for release packages; gofmt cleanup; file the audit ([#238](https://github.com/tmac1973/llama-toolchest/issues/238)) ([39a4b31](https://github.com/tmac1973/llama-toolchest/commit/39a4b31f39c2fbd9101e37ef05137ed1e7154cd9))

## [2.34.2](https://github.com/tmac1973/llama-toolchest/compare/v2.34.1...v2.34.2) (2026-10-05)


### Bug Fixes

* cleanup from the code duplication audit ([#236](https://github.com/tmac1973/llama-toolchest/issues/236)) ([358aa4c](https://github.com/tmac1973/llama-toolchest/commit/358aa4c1f9275989766ecc36dc6299246adfc4e5))

## [2.34.1](https://github.com/tmac1973/llama-toolchest/compare/v2.34.0...v2.34.1) (2026-10-05)


### Bug Fixes

* bugs found by the code duplication audit ([#234](https://github.com/tmac1973/llama-toolchest/issues/234)) ([d364549](https://github.com/tmac1973/llama-toolchest/commit/d36454979713c12f57372117df33829d836ecfdf))

## [2.34.0](https://github.com/tmac1973/llama-toolchest/compare/v2.33.4...v2.34.0) (2026-10-03)


### Features

* per-model setting for reasoning in conversation history ([#231](https://github.com/tmac1973/llama-toolchest/issues/231)) ([446c427](https://github.com/tmac1973/llama-toolchest/commit/446c4278b0f19f751bf695ecd0a96e74beb7b2d4))
* shared context between parallel conversations ([#232](https://github.com/tmac1973/llama-toolchest/issues/232)) ([1ed03e5](https://github.com/tmac1973/llama-toolchest/commit/1ed03e5695e3142c999902cca309bfad8c84b15c))


### Bug Fixes

* Direct I/O uses --load-mode dio, which current llama.cpp requires ([#228](https://github.com/tmac1973/llama-toolchest/issues/228)) ([13a944d](https://github.com/tmac1973/llama-toolchest/commit/13a944de4beda5ccdf719ad747ac5e511f6d1769))
* the CUDA Graphs toggle can turn graphs off ([#230](https://github.com/tmac1973/llama-toolchest/issues/230)) ([b9e5ab4](https://github.com/tmac1973/llama-toolchest/commit/b9e5ab42bc6e361e2107e2ca254ae48422cdbd25))

## [2.33.4](https://github.com/tmac1973/llama-toolchest/compare/v2.33.3...v2.33.4) (2026-10-03)


### Bug Fixes

* plans budget each GPU from what other programs leave free ([#226](https://github.com/tmac1973/llama-toolchest/issues/226)) ([151fee8](https://github.com/tmac1973/llama-toolchest/commit/151fee85d6bb5120b74bf6f19806f19adfe8080f))
* restart indicators appear exactly when a config change needs them ([#227](https://github.com/tmac1973/llama-toolchest/issues/227)) ([77c73af](https://github.com/tmac1973/llama-toolchest/commit/77c73af318f9ec695c5b6186b97051c05ef3845e))
* ROCm's VRAM estimate gets one-card coefficients and the newer terms ([#223](https://github.com/tmac1973/llama-toolchest/issues/223)) ([1d3ecd6](https://github.com/tmac1973/llama-toolchest/commit/1d3ecd6685f6ecef21713c6bc336ce260d9e359c))

## [2.33.3](https://github.com/tmac1973/llama-toolchest/compare/v2.33.2...v2.33.3) (2026-10-03)


### Bug Fixes

* capability evaluations balance expert offload across GPUs too ([#218](https://github.com/tmac1973/llama-toolchest/issues/218)) ([34693ce](https://github.com/tmac1973/llama-toolchest/commit/34693ced3f935bac9879abeab1ffebfbbfba3225))
* CUDA gets its own VRAM estimate coefficients, measured on compute2 ([#219](https://github.com/tmac1973/llama-toolchest/issues/219)) ([0c6ffd1](https://github.com/tmac1973/llama-toolchest/commit/0c6ffd1b03cdf2af1262fbb512c9f7ed9ecd57df))

## [2.33.2](https://github.com/tmac1973/llama-toolchest/compare/v2.33.1...v2.33.2) (2026-10-02)


### Bug Fixes

* a running download in a quant subfolder is not also shown as incomplete ([#215](https://github.com/tmac1973/llama-toolchest/issues/215)) ([7653fe2](https://github.com/tmac1973/llama-toolchest/commit/7653fe2d13963cef53dc3333f41833fccc9f3555))
* expert offload over several GPUs gets a split balanced by size ([#217](https://github.com/tmac1973/llama-toolchest/issues/217)) ([097f0cb](https://github.com/tmac1973/llama-toolchest/commit/097f0cb4706457a5f4cbcc11b9f296b3718e9146))
* the file table says what the embedding-table figure is ([#214](https://github.com/tmac1973/llama-toolchest/issues/214)) ([ff14eda](https://github.com/tmac1973/llama-toolchest/commit/ff14eda4fa444b8c8f0498144a4c5b205d444091))

## [2.33.1](https://github.com/tmac1973/llama-toolchest/compare/v2.33.0...v2.33.1) (2026-10-02)


### Bug Fixes

* recommendations count embedding tables kept in system memory, and the VRAM column shows the plan ([#212](https://github.com/tmac1973/llama-toolchest/issues/212)) ([f332dc6](https://github.com/tmac1973/llama-toolchest/commit/f332dc64b1702471ef9d1dd4abd558352a2fb299))

## [2.33.0](https://github.com/tmac1973/llama-toolchest/compare/v2.32.0...v2.33.0) (2026-10-02)


### Features

* find recommended models on the Download Models tab ([#211](https://github.com/tmac1973/llama-toolchest/issues/211)) ([b240268](https://github.com/tmac1973/llama-toolchest/commit/b2402688d6762ac752eefc2548da54fd1e71ba03))


### Bug Fixes

* the benchmark job list updates when a job finishes ([#209](https://github.com/tmac1973/llama-toolchest/issues/209)) ([04f856a](https://github.com/tmac1973/llama-toolchest/commit/04f856a1406602ddfad6bf8419cb3f81be8a66c5))

## [2.32.0](https://github.com/tmac1973/llama-toolchest/compare/v2.31.1...v2.32.0) (2026-10-01)


### Features

* show GPU fan speed in the sidebar ([#207](https://github.com/tmac1973/llama-toolchest/issues/207)) ([62fd8bb](https://github.com/tmac1973/llama-toolchest/commit/62fd8bb8d030c80ed6582160db19d0b694f79a05))

## [2.31.1](https://github.com/tmac1973/llama-toolchest/compare/v2.31.0...v2.31.1) (2026-10-01)


### Bug Fixes

* Autotune and Autoconfigure reject settings that leave a GPU nearly full ([#205](https://github.com/tmac1973/llama-toolchest/issues/205)) ([48bde16](https://github.com/tmac1973/llama-toolchest/commit/48bde161d15d2982ae4afd32882625bda606391c))

## [2.31.0](https://github.com/tmac1973/llama-toolchest/compare/v2.30.5...v2.31.0) (2026-10-01)


### Features

* compare saved profiles in a batch job ([#203](https://github.com/tmac1973/llama-toolchest/issues/203)) ([bc21ca4](https://github.com/tmac1973/llama-toolchest/commit/bc21ca4acdad04a9ba24d5153092f20662e61cf3))
* delete several benchmark jobs at once from the job list ([#202](https://github.com/tmac1973/llama-toolchest/issues/202)) ([5f84c35](https://github.com/tmac1973/llama-toolchest/commit/5f84c35c860eccead8cfb1bc3db377eba5419c90))


### Bug Fixes

* show the CPU Expert Layers field once, and let the builder tests run with signed tags ([#201](https://github.com/tmac1973/llama-toolchest/issues/201)) ([18c0f88](https://github.com/tmac1973/llama-toolchest/commit/18c0f882ff70e0ffcbc83c01ad063701ce9d6f9a))

## [2.30.5](https://github.com/tmac1973/llama-toolchest/compare/v2.30.4...v2.30.5) (2026-09-30)


### Bug Fixes

* write only the llama-server options the running build accepts, replay the newest log lines, and let autotune measure a separate draft model ([#199](https://github.com/tmac1973/llama-toolchest/issues/199)) ([acd6d1d](https://github.com/tmac1973/llama-toolchest/commit/acd6d1dd582a9e3ecebdca07b91ab8448946dddf))

## [2.30.4](https://github.com/tmac1973/llama-toolchest/compare/v2.30.3...v2.30.4) (2026-09-30)


### Bug Fixes

* Autoconfigure loads the settings it proposes to check that they run, and adjusts them when they run out of memory ([#197](https://github.com/tmac1973/llama-toolchest/issues/197)) ([ac41017](https://github.com/tmac1973/llama-toolchest/commit/ac410179c3ec6021179280b19753cd865132576b))

## [2.30.3](https://github.com/tmac1973/llama-toolchest/compare/v2.30.2...v2.30.3) (2026-09-30)


### Bug Fixes

* record why a benchmark cell failed, and give up on a draft model that cannot load after it fails alone ([#194](https://github.com/tmac1973/llama-toolchest/issues/194)) ([cb0c4f4](https://github.com/tmac1973/llama-toolchest/commit/cb0c4f4adb9bf0443aa81dec1aab617f016faeda))
* save what autotune measured when the starting profile itself cannot be measured ([#195](https://github.com/tmac1973/llama-toolchest/issues/195)) ([8c2e978](https://github.com/tmac1973/llama-toolchest/commit/8c2e9782620b917439b85ea8ce791c42b71d8dec))

## [2.30.2](https://github.com/tmac1973/llama-toolchest/compare/v2.30.1...v2.30.2) (2026-09-24)


### Bug Fixes

* resolve the active build properly before autotune starts or resumes ([#192](https://github.com/tmac1973/llama-toolchest/issues/192)) ([9cb9ed5](https://github.com/tmac1973/llama-toolchest/commit/9cb9ed552f0208f5552702dc65621bb63aeffd11))

## [2.30.1](https://github.com/tmac1973/llama-toolchest/compare/v2.30.0...v2.30.1) (2026-09-22)


### Bug Fixes

* recover from a llama.cpp clone that never finished, instead of retrying a fetch that cannot succeed ([#190](https://github.com/tmac1973/llama-toolchest/issues/190)) ([6329012](https://github.com/tmac1973/llama-toolchest/commit/6329012bfbf26019e0dd5a2dc5af4485d19a38d3))

## [2.30.0](https://github.com/tmac1973/llama-toolchest/compare/v2.29.4...v2.30.0) (2026-09-22)


### Features

* offer an experimental ROCm 10 container alongside the stable one ([#188](https://github.com/tmac1973/llama-toolchest/issues/188)) ([c81497e](https://github.com/tmac1973/llama-toolchest/commit/c81497e923391efb093329a70171bc9a18da0027))

## [2.29.4](https://github.com/tmac1973/llama-toolchest/compare/v2.29.3...v2.29.4) (2026-09-20)


### Bug Fixes

* show a saved profile straight away, keep the maximum context that was asked for, and give the sweep column room to be read ([#186](https://github.com/tmac1973/llama-toolchest/issues/186)) ([a9637a7](https://github.com/tmac1973/llama-toolchest/commit/a9637a702df214268e1009c188de168a791c5896))

## [2.29.3](https://github.com/tmac1973/llama-toolchest/compare/v2.29.2...v2.29.3) (2026-09-20)


### Bug Fixes

* **benchmarks:** keep the results visible when a sweep is wide ([#184](https://github.com/tmac1973/llama-toolchest/issues/184)) ([3deb02b](https://github.com/tmac1973/llama-toolchest/commit/3deb02b8e3c6bab258e9c65d0624ab60eefb78b8))

## [2.29.2](https://github.com/tmac1973/llama-toolchest/compare/v2.29.1...v2.29.2) (2026-09-20)


### Bug Fixes

* give the CUDA container the shared memory NCCL needs, and stop re-measuring a setting that keeps failing ([#182](https://github.com/tmac1973/llama-toolchest/issues/182)) ([8410ea2](https://github.com/tmac1973/llama-toolchest/commit/8410ea2c2f8306de3800ae6f37150325ef47ba6f))

## [2.29.1](https://github.com/tmac1973/llama-toolchest/compare/v2.29.0...v2.29.1) (2026-09-20)


### Bug Fixes

* **vram:** count the memory a layer split and speculative decoding really use ([#180](https://github.com/tmac1973/llama-toolchest/issues/180)) ([37a7e8c](https://github.com/tmac1973/llama-toolchest/commit/37a7e8c4f12a94b4c425d9824269328778d06143))

## [2.29.0](https://github.com/tmac1973/llama-toolchest/compare/v2.28.1...v2.29.0) (2026-09-20)


### Features

* Autotune — measure a model's settings and keep the fastest ([#179](https://github.com/tmac1973/llama-toolchest/issues/179)) ([bf5467e](https://github.com/tmac1973/llama-toolchest/commit/bf5467e97504af9b5ff37d93f9cd0ed128697d9f))
* saved model profiles and Autoconfigure ([#177](https://github.com/tmac1973/llama-toolchest/issues/177)) ([7587a73](https://github.com/tmac1973/llama-toolchest/commit/7587a73daba897bacb145234a720d71358b13b08))

## [2.28.1](https://github.com/tmac1973/llama-toolchest/compare/v2.28.0...v2.28.1) (2026-09-09)


### Bug Fixes

* **benchmarks:** stop Ad-Hoc Runs claiming completed while a run is going ([#175](https://github.com/tmac1973/llama-toolchest/issues/175)) ([5258b48](https://github.com/tmac1973/llama-toolchest/commit/5258b483ccaa1c26d43678a555edc41c04cc07c5))

## [2.28.0](https://github.com/tmac1973/llama-toolchest/compare/v2.27.0...v2.28.0) (2026-09-08)


### Features

* **spec:** run a draft method and an n-gram assist together ([#174](https://github.com/tmac1973/llama-toolchest/issues/174)) ([a11f91a](https://github.com/tmac1973/llama-toolchest/commit/a11f91ae259bf71d4693c16443ab6ff3a160a7f1))


### Bug Fixes

* **models:** detect MTP drafter heads that share the model's architecture ([#171](https://github.com/tmac1973/llama-toolchest/issues/171)) ([aedfb96](https://github.com/tmac1973/llama-toolchest/commit/aedfb962ed2e69060b2183e23756b998db4a2894))

## [2.27.0](https://github.com/tmac1973/llama-toolchest/compare/v2.26.0...v2.27.0) (2026-09-01)


### Features

* **benchmarks:** hide the compare columns every run shares ([#169](https://github.com/tmac1973/llama-toolchest/issues/169)) ([0a1c43e](https://github.com/tmac1973/llama-toolchest/commit/0a1c43ec55e3cba64a2e3f6d214ffced4546b446))
* **benchmarks:** record the memory each cell's load used ([#169](https://github.com/tmac1973/llama-toolchest/issues/169)) ([c5d14bf](https://github.com/tmac1973/llama-toolchest/commit/c5d14bf1c27a8ae2565ec7035de6123442602bd7))
* **memreport:** measure what a model load actually allocates ([#169](https://github.com/tmac1973/llama-toolchest/issues/169)) ([cf6316b](https://github.com/tmac1973/llama-toolchest/commit/cf6316b7d64a7c54a0f44a94f36db4ae3d8baac6))
* **models:** check the VRAM estimate term by term, not just in total ([#169](https://github.com/tmac1973/llama-toolchest/issues/169)) ([6e54f4a](https://github.com/tmac1973/llama-toolchest/commit/6e54f4ac7f321f806dcec4a5485d2a34d8ccd457))

## [2.26.0](https://github.com/tmac1973/llama-toolchest/compare/v2.25.2...v2.26.0) (2026-08-29)


### Features

* **benchmarks:** sweep per-layer embedding mode and extra flags ([#160](https://github.com/tmac1973/llama-toolchest/issues/160)) ([c73a485](https://github.com/tmac1973/llama-toolchest/commit/c73a4854c290464410b550e270cac5b215222ba0))
* **browse:** show the file list at once, fill VRAM figures as they arrive ([#168](https://github.com/tmac1973/llama-toolchest/issues/168)) ([34cccf4](https://github.com/tmac1973/llama-toolchest/commit/34cccf40b7312214f479b71be4b3b137c95c4c30))
* **memreport:** parse llama.cpp's per-buffer memory report ([#163](https://github.com/tmac1973/llama-toolchest/issues/163)) ([41a1736](https://github.com/tmac1973/llama-toolchest/commit/41a1736d2c6a56a4ec4056b5068c484f227ff11e))
* **models:** estimate VRAM from what llama.cpp actually allocates ([#167](https://github.com/tmac1973/llama-toolchest/issues/167)) ([1a85e0e](https://github.com/tmac1973/llama-toolchest/commit/1a85e0e376668c2938a37288d089e375859c3877))
* **settings:** curate the llama.cpp log verbosity, and expose the PLE table size ([#162](https://github.com/tmac1973/llama-toolchest/issues/162)) ([b3004ef](https://github.com/tmac1973/llama-toolchest/commit/b3004efa0271467eee59eb47f208a4bcb4827f67))


### Bug Fixes

* **models:** make the Flash Attention toggle actually turn it off ([#164](https://github.com/tmac1973/llama-toolchest/issues/164)) ([4894b10](https://github.com/tmac1973/llama-toolchest/commit/4894b10b397330536ad303d3cd09548fb9b28d68))
* **models:** reject flash attention off with a quantized KV cache ([#165](https://github.com/tmac1973/llama-toolchest/issues/165)) ([0370648](https://github.com/tmac1973/llama-toolchest/commit/0370648f5fc0078b397321e5a016725334088127))
* **models:** stop counting recurrent layers in a hybrid's KV cache ([#166](https://github.com/tmac1973/llama-toolchest/issues/166)) ([b0bf873](https://github.com/tmac1973/llama-toolchest/commit/b0bf873edd80191849b95a7b75469700f2af622d))

## [2.25.2](https://github.com/tmac1973/llama-toolchest/compare/v2.25.1...v2.25.2) (2026-08-29)


### Bug Fixes

* **models:** apply the per-layer embedding scan to already-downloaded models ([#157](https://github.com/tmac1973/llama-toolchest/issues/157)) ([1d3c0b2](https://github.com/tmac1973/llama-toolchest/commit/1d3c0b2033f206a92ab9b9e1b1deb94446a8dfe0))

## [2.25.1](https://github.com/tmac1973/llama-toolchest/compare/v2.25.0...v2.25.1) (2026-08-29)


### Bug Fixes

* **models:** find the embedding table in a split model's later shards ([#155](https://github.com/tmac1973/llama-toolchest/issues/155)) ([9c19f0b](https://github.com/tmac1973/llama-toolchest/commit/9c19f0b0462bcb6f1c9b0e0d1a7843a10f381942))

## [2.25.0](https://github.com/tmac1973/llama-toolchest/compare/v2.24.0...v2.25.0) (2026-08-28)


### Features

* **browse:** exclude streamed embedding tables from the VRAM estimate ([#153](https://github.com/tmac1973/llama-toolchest/issues/153)) ([a0d23cb](https://github.com/tmac1973/llama-toolchest/commit/a0d23cb1e458b851f4fc890551af502fa0040b27))

## [2.24.0](https://github.com/tmac1973/llama-toolchest/compare/v2.23.0...v2.24.0) (2026-08-28)


### Features

* **models:** search and download from ModelScope alongside HuggingFace ([#151](https://github.com/tmac1973/llama-toolchest/issues/151)) ([32443d0](https://github.com/tmac1973/llama-toolchest/commit/32443d0a756d02a498eb1b6551563e7861af5443))

## [2.23.0](https://github.com/tmac1973/llama-toolchest/compare/v2.22.3...v2.23.0) (2026-08-27)


### Features

* **models:** first-class control for per-layer embedding tables ([#149](https://github.com/tmac1973/llama-toolchest/issues/149)) ([4b4d53b](https://github.com/tmac1973/llama-toolchest/commit/4b4d53b7313c06ac2312a6dd54a5fb8641f74782))

## [2.22.3](https://github.com/tmac1973/llama-toolchest/compare/v2.22.2...v2.22.3) (2026-08-27)


### Bug Fixes

* **builder:** make the ROCm host build actually compile on Debian/Ubuntu ([#147](https://github.com/tmac1973/llama-toolchest/issues/147)) ([d3dd0ee](https://github.com/tmac1973/llama-toolchest/commit/d3dd0eebc5d1e17e51c950b68561ff6499e08ee8))
* **setup:** don't offer AMD's ROCm repo where AMD publishes none ([#148](https://github.com/tmac1973/llama-toolchest/issues/148)) ([05c9996](https://github.com/tmac1973/llama-toolchest/commit/05c9996352750fdea7c5bfda7b35356f2634e73e))
* **setup:** install the ROCm dev packages the HIP build actually needs ([#145](https://github.com/tmac1973/llama-toolchest/issues/145)) ([4ec7a19](https://github.com/tmac1973/llama-toolchest/commit/4ec7a19c57ac44c400310e788dd21aacdc8fc13d))

## [2.22.2](https://github.com/tmac1973/llama-toolchest/compare/v2.22.1...v2.22.2) (2026-08-25)


### Bug Fixes

* **setup:** detect ROCm by what's installed, not by package name ([#143](https://github.com/tmac1973/llama-toolchest/issues/143)) ([ff5a399](https://github.com/tmac1973/llama-toolchest/commit/ff5a3997665a1fe4b2dd73d383f86dbba282ae4a)), closes [#142](https://github.com/tmac1973/llama-toolchest/issues/142)

## [2.22.1](https://github.com/tmac1973/llama-toolchest/compare/v2.22.0...v2.22.1) (2026-08-18)


### Bug Fixes

* **benchmarks:** open visualizations in the current tab ([#140](https://github.com/tmac1973/llama-toolchest/issues/140)) ([96fd5ee](https://github.com/tmac1973/llama-toolchest/commit/96fd5eea984965a6094d03c4adb1dbf252b90774))

## [2.22.0](https://github.com/tmac1973/llama-toolchest/compare/v2.21.2...v2.22.0) (2026-08-18)


### Features

* **builds:** support llama.cpp semver release tags alongside b-tags ([#139](https://github.com/tmac1973/llama-toolchest/issues/139)) ([158e8cd](https://github.com/tmac1973/llama-toolchest/commit/158e8cdc84c026419251055d8f759f09e0e2cde8))


### Bug Fixes

* **models:** stop restart indicators overlapping the model name ([#137](https://github.com/tmac1973/llama-toolchest/issues/137)) ([55d60b9](https://github.com/tmac1973/llama-toolchest/commit/55d60b9aed67d90e8b2bca90a3a010fa2b8ee3b6))

## [2.21.2](https://github.com/tmac1973/llama-toolchest/compare/v2.21.1...v2.21.2) (2026-08-18)


### Bug Fixes

* **models:** surface rejected config saves instead of freezing silently ([#135](https://github.com/tmac1973/llama-toolchest/issues/135)) ([611f004](https://github.com/tmac1973/llama-toolchest/commit/611f004b3ee8770a301177e4c175ce72baec491e))

## [2.21.1](https://github.com/tmac1973/llama-toolchest/compare/v2.21.0...v2.21.1) (2026-08-17)


### Bug Fixes

* **benchmarks:** solid background in exported chart PNGs ([#133](https://github.com/tmac1973/llama-toolchest/issues/133)) ([ae62dbb](https://github.com/tmac1973/llama-toolchest/commit/ae62dbb3a2cdc71669df2a4dd63681ccb5200bfb))

## [2.21.0](https://github.com/tmac1973/llama-toolchest/compare/v2.20.0...v2.21.0) (2026-08-17)


### Features

* **benchmarks:** leaderboard, Pareto, faceted heatmaps, parallel coordinates ([#131](https://github.com/tmac1973/llama-toolchest/issues/131)) ([cf2c9db](https://github.com/tmac1973/llama-toolchest/commit/cf2c9db92f58892f0435e3988bab3ac4490a66b2))

## [2.20.0](https://github.com/tmac1973/llama-toolchest/compare/v2.19.0...v2.20.0) (2026-08-17)


### Features

* **models:** remember which sampling preset is applied ([#130](https://github.com/tmac1973/llama-toolchest/issues/130)) ([22fbbed](https://github.com/tmac1973/llama-toolchest/commit/22fbbedf16d68eba720d9c24b925c92e81627232))


### Bug Fixes

* **benchmarks:** readable hover text and full-width visualization page ([#128](https://github.com/tmac1973/llama-toolchest/issues/128)) ([b80b0a5](https://github.com/tmac1973/llama-toolchest/commit/b80b0a569049b1709c1f5ac5eccd89e92d758ce2))

## [2.19.0](https://github.com/tmac1973/llama-toolchest/compare/v2.18.2...v2.19.0) (2026-08-16)


### Features

* **benchmarks:** capability evaluations (perplexity, KL divergence, HellaSwag, Winogrande) ([#124](https://github.com/tmac1973/llama-toolchest/issues/124)) ([4f7ba23](https://github.com/tmac1973/llama-toolchest/commit/4f7ba23637f4b6c1af91a6d8c1b40ddce1126802))
* **benchmarks:** visualization page for a selection of runs ([#127](https://github.com/tmac1973/llama-toolchest/issues/127)) ([3d37254](https://github.com/tmac1973/llama-toolchest/commit/3d372542c923710e0bb60caaaa7c46ce9814b707))


### Bug Fixes

* **benchmarks:** make "Compare Selected" able to show which run won ([#126](https://github.com/tmac1973/llama-toolchest/issues/126)) ([c9cc03c](https://github.com/tmac1973/llama-toolchest/commit/c9cc03c819e15cec25f5774105cc1d83c8e31aa3))

## [2.18.2](https://github.com/tmac1973/llama-toolchest/compare/v2.18.1...v2.18.2) (2026-08-15)


### Bug Fixes

* **monitor:** match rocm-smi rows to KFD positions by PCI bus address ([#121](https://github.com/tmac1973/llama-toolchest/issues/121)) ([ab57617](https://github.com/tmac1973/llama-toolchest/commit/ab576179164b98d395ed41d50d6e89c5566ef9bd))

## [2.18.1](https://github.com/tmac1973/llama-toolchest/compare/v2.18.0...v2.18.1) (2026-08-15)


### Bug Fixes

* **monitor:** map rocm-smi card numbers to KFD positions ([#119](https://github.com/tmac1973/llama-toolchest/issues/119)) ([7628a95](https://github.com/tmac1973/llama-toolchest/commit/7628a95044798556ed620d1dabcbf95c7e61177f))

## [2.18.0](https://github.com/tmac1973/llama-toolchest/compare/v2.17.3...v2.18.0) (2026-08-15)


### Features

* **benchmarks:** speculative decoding off value and per-mode settings in jobs ([#118](https://github.com/tmac1973/llama-toolchest/issues/118)) ([9eb991b](https://github.com/tmac1973/llama-toolchest/commit/9eb991b1efc36408e4bcb293999e8cf777529422))
* build-flag audit, runtime env rework, iGPU handling, saved flag sets ([#113](https://github.com/tmac1973/llama-toolchest/issues/113)) ([8eb385b](https://github.com/tmac1973/llama-toolchest/commit/8eb385ba9283e8f4c88cd3274f220c7b41f6700f))
* configuration backup & restore with pending-config auto-claim ([#116](https://github.com/tmac1973/llama-toolchest/issues/116)) ([867deb6](https://github.com/tmac1973/llama-toolchest/commit/867deb68ad6d3f25b052ea9e335cc01404b76b35))


### Bug Fixes

* **downloads:** join the download goroutine on cancel and resume-eviction ([#115](https://github.com/tmac1973/llama-toolchest/issues/115)) ([f9c04ba](https://github.com/tmac1973/llama-toolchest/commit/f9c04bad946f07b7a3350865dbc32b87666e4d8b))

## [2.17.3](https://github.com/tmac1973/llama-toolchest/compare/v2.17.2...v2.17.3) (2026-08-15)


### Bug Fixes

* **gpu:** restrict model instances to their assigned GPUs with --device ([#111](https://github.com/tmac1973/llama-toolchest/issues/111)) ([984f8a1](https://github.com/tmac1973/llama-toolchest/commit/984f8a1ee7435122c7a84c8135342a4410330fe4))

## [2.17.2](https://github.com/tmac1973/llama-toolchest/compare/v2.17.1...v2.17.2) (2026-08-14)


### Bug Fixes

* **units:** report binary sizes as GiB/MiB in benchmark exports and UI ([#109](https://github.com/tmac1973/llama-toolchest/issues/109)) ([21bca4a](https://github.com/tmac1973/llama-toolchest/commit/21bca4a40ee282470e359cf762ab55318d2b7a8a))

## [2.17.1](https://github.com/tmac1973/llama-toolchest/compare/v2.17.0...v2.17.1) (2026-08-14)


### Bug Fixes

* **downloads:** stop stale cached pages rendering 'null' into the Models page ([#106](https://github.com/tmac1973/llama-toolchest/issues/106)) ([0c18d5b](https://github.com/tmac1973/llama-toolchest/commit/0c18d5b4d5664cacfc1292eda66e50ffc9b44323))
* **downloads:** stop the Pause/Resume buttons overflowing the card ([#108](https://github.com/tmac1973/llama-toolchest/issues/108)) ([556a614](https://github.com/tmac1973/llama-toolchest/commit/556a61455aa0fcdd722733be1b16d14b62b4c50f))

## [2.17.0](https://github.com/tmac1973/llama-toolchest/compare/v2.16.5...v2.17.0) (2026-08-14)


### Features

* **downloads:** merge download panels into one card with pause/resume/discard ([#105](https://github.com/tmac1973/llama-toolchest/issues/105)) ([ae6fc3d](https://github.com/tmac1973/llama-toolchest/commit/ae6fc3da0f91ae69ca87bc7e825ff988dfb4f349))
* **presets:** fetch sampling presets at model download time ([#103](https://github.com/tmac1973/llama-toolchest/issues/103)) ([906103a](https://github.com/tmac1973/llama-toolchest/commit/906103a13fa9f5bd232b17a2fe52e88073a0e0d6))

## [2.16.5](https://github.com/tmac1973/llama-toolchest/compare/v2.16.4...v2.16.5) (2026-08-03)


### Bug Fixes

* **build:** force git checkout so a dirty clone can't block builds ([#101](https://github.com/tmac1973/llama-toolchest/issues/101)) ([a693c4d](https://github.com/tmac1973/llama-toolchest/commit/a693c4d4a55e99ec71a703fa500b1e5b5e0e4c8d)), closes [#100](https://github.com/tmac1973/llama-toolchest/issues/100)

## [2.16.4](https://github.com/tmac1973/llama-toolchest/compare/v2.16.3...v2.16.4) (2026-08-03)


### Bug Fixes

* **build:** surface git-phase logging and error detail ([#98](https://github.com/tmac1973/llama-toolchest/issues/98)) ([3877e39](https://github.com/tmac1973/llama-toolchest/commit/3877e39cb5d99fe2e98396bb9048542e3d8c52bf)), closes [#97](https://github.com/tmac1973/llama-toolchest/issues/97)

## [2.16.3](https://github.com/tmac1973/llama-toolchest/compare/v2.16.2...v2.16.3) (2026-07-24)


### Bug Fixes

* **obs:** show a single averaged row per model in live performance ([#95](https://github.com/tmac1973/llama-toolchest/issues/95)) ([e333e10](https://github.com/tmac1973/llama-toolchest/commit/e333e10698de2d3a269d7e5fe01b01e60272a08c))

## [2.16.2](https://github.com/tmac1973/llama-toolchest/compare/v2.16.1...v2.16.2) (2026-07-19)


### Bug Fixes

* **obs:** report benchmark and live throughput per prompt size, matching llama-bench ([#93](https://github.com/tmac1973/llama-toolchest/issues/93)) ([feadda3](https://github.com/tmac1973/llama-toolchest/commit/feadda317fe353a71b6930276ba459d3ad84abcd))

## [2.16.1](https://github.com/tmac1973/llama-toolchest/compare/v2.16.0...v2.16.1) (2026-07-19)


### Bug Fixes

* **bench:** prompt-cache contamination across prompt sizes, and batch/ubatch in results UI ([#91](https://github.com/tmac1973/llama-toolchest/issues/91)) ([9ae7371](https://github.com/tmac1973/llama-toolchest/commit/9ae7371bdce6e0e14d677af6988bbe9367ba24b5))

## [2.16.0](https://github.com/tmac1973/llama-toolchest/compare/v2.15.1...v2.16.0) (2026-07-18)


### Features

* **bench:** parameter sweeps, working config overrides, and ROCm flag corrections ([#90](https://github.com/tmac1973/llama-toolchest/issues/90)) ([359bf4b](https://github.com/tmac1973/llama-toolchest/commit/359bf4b4d790be00cc2c11b003bb351ce1a405cb))


### Bug Fixes

* **build:** correct Go module path to github.com/tmac1973/llama-toolchest ([#88](https://github.com/tmac1973/llama-toolchest/issues/88)) ([f7871d7](https://github.com/tmac1973/llama-toolchest/commit/f7871d7a0b7b873977dadbf5ebf1362e66e4e0e2))

## [2.15.1](https://github.com/tmac1973/llama-toolchest/compare/v2.15.0...v2.15.1) (2026-07-15)


### Bug Fixes

* **ui:** drop sidebar brand badge, enlarge sidebar text ([#86](https://github.com/tmac1973/llama-toolchest/issues/86)) ([74c2949](https://github.com/tmac1973/llama-toolchest/commit/74c29493a7344fb60c29bd0081dbbb1886640916))

## [2.15.0](https://github.com/tmac1973/llama-toolchest/compare/v2.14.0...v2.15.0) (2026-07-15)


### Features

* **models:** recognize FP4 quants (ROCmFP4, NVFP4, bare FP4) ([#83](https://github.com/tmac1973/llama-toolchest/issues/83)) ([53d2d8a](https://github.com/tmac1973/llama-toolchest/commit/53d2d8a30168f33f8f7865ece80056e46b128580))
* **ui:** shared UI refresh + optional Graphite theme ([#85](https://github.com/tmac1973/llama-toolchest/issues/85)) ([bc64754](https://github.com/tmac1973/llama-toolchest/commit/bc64754d7ddf269ebadc3ddf81dfd3ecbf73d94a))


### Bug Fixes

* **dashboard:** keep toggled-off models in the Available list until restart ([#82](https://github.com/tmac1973/llama-toolchest/issues/82)) ([220315d](https://github.com/tmac1973/llama-toolchest/commit/220315d19fd9cf632f465ce5920443565f0e9ca0))

## [2.14.0](https://github.com/tmac1973/llama-toolchest/compare/v2.13.1...v2.14.0) (2026-07-10)


### Features

* **builder:** add HIP Fast Math toggle to ROCm build options ([#80](https://github.com/tmac1973/llama-toolchest/issues/80)) ([2decf1c](https://github.com/tmac1973/llama-toolchest/commit/2decf1c07f3976ea83db46d21e11f9efdf8c5d40))


### Refactors

* eliminate code duplication found by the duplication audit ([#79](https://github.com/tmac1973/llama-toolchest/issues/79)) ([0a01e47](https://github.com/tmac1973/llama-toolchest/commit/0a01e47f520ad65a11ceb45ceed8f0e219c40da9))

## [2.13.1](https://github.com/tmac1973/llama-toolchest/compare/v2.13.0...v2.13.1) (2026-06-27)


### Bug Fixes

* **dashboard:** only list router-known models as available ([#77](https://github.com/tmac1973/llama-toolchest/issues/77)) ([5ad4c35](https://github.com/tmac1973/llama-toolchest/commit/5ad4c3503f7d3db250405e33c9f69a89ee5d8585))

## [2.13.0](https://github.com/tmac1973/llama-toolchest/compare/v2.12.0...v2.13.0) (2026-06-22)


### Features

* optional secure deploy (Caddy reverse proxy) + scriptable installer ([622ec3d](https://github.com/tmac1973/llama-toolchest/commit/622ec3d785b6ebb6823afdc2d5b0c0fc93c65f15))
* **setup:** optional secure deploy (Caddy reverse proxy) + scriptable installer ([1bbcfa5](https://github.com/tmac1973/llama-toolchest/commit/1bbcfa5409e53d7fe40636b65c71a38cb134a9fb))

## [2.12.0](https://github.com/tmac1973/llama-toolchest/compare/v2.11.0...v2.12.0) (2026-06-20)


### Features

* **api:** expose model capabilities for client auto-discovery ([241a9f4](https://github.com/tmac1973/llama-toolchest/commit/241a9f4465e65a6b68eaad5d2a3c0288bc2e373c))
* expose model capabilities for client auto-discovery ([107ea5a](https://github.com/tmac1973/llama-toolchest/commit/107ea5ab46fd32744aa16843e4ef8d41a71df8d1))

## [2.11.0](https://github.com/tmac1973/llama-toolchest/compare/v2.10.2...v2.11.0) (2026-06-19)


### Features

* **models:** surface incomplete downloads with in-place resume ([701221c](https://github.com/tmac1973/llama-toolchest/commit/701221c87f946aa78490807ca6b5792bac623314))


### Bug Fixes

* **config:** discover system config at /etc/llama-toolchest ([d332764](https://github.com/tmac1973/llama-toolchest/commit/d3327640252dd9250f36d8fa921e3d5755a23c51))
* correct GPU detection — name by Device Type + pin CUDA order ([#68](https://github.com/tmac1973/llama-toolchest/issues/68)) ([7c6081e](https://github.com/tmac1973/llama-toolchest/commit/7c6081ee9c345908db358eb909c2b302903baad8))
* discover system config at /etc/llama-toolchest ([#61](https://github.com/tmac1973/llama-toolchest/issues/61)) ([62e4868](https://github.com/tmac1973/llama-toolchest/commit/62e48688c190d50af51e825ad9bdb6435ed4a144))
* **monitor:** label ROCm GPUs by Device Type, not CPU-name blacklist ([aeaf79c](https://github.com/tmac1973/llama-toolchest/commit/aeaf79c331fadd113909771e2968895fc1be19cd))
* parse extra flags shell-style to preserve spaces ([#67](https://github.com/tmac1973/llama-toolchest/issues/67)) ([529a379](https://github.com/tmac1973/llama-toolchest/commit/529a3791928534cb22fb3c4d487c84fd8979253d))
* **preset:** parse extra flags shell-style to preserve spaces ([c4be663](https://github.com/tmac1973/llama-toolchest/commit/c4be6637f1c3b120361270d0c0a5a1d92e5977f0))
* **process:** pin CUDA_DEVICE_ORDER=PCI_BUS_ID for llama-server ([6d0fbd0](https://github.com/tmac1973/llama-toolchest/commit/6d0fbd0f9cc422998b1cab8e1b50bc997d9f7d15))

## [2.10.2](https://github.com/tmac1973/llama-toolchest/compare/v2.10.1...v2.10.2) (2026-06-09)


### Bug Fixes

* **quant:** re-derive persisted quant on registry load ([b7a2fcd](https://github.com/tmac1973/llama-toolchest/commit/b7a2fcd7b9fe24c46aa8dc84f824ca6ee1be07b6))
* **quant:** re-derive persisted quant on registry load ([d36d818](https://github.com/tmac1973/llama-toolchest/commit/d36d818e5e56311eff0e0c6469287b0a83b7aeb3))

## [2.10.1](https://github.com/tmac1973/llama-toolchest/compare/v2.10.0...v2.10.1) (2026-06-09)


### Bug Fixes

* **compose:** pin image name so Quadlet unit can find the built image ([cc4b05f](https://github.com/tmac1973/llama-toolchest/commit/cc4b05f67a3c1a86a81b270c70012ec189dd67d3))
* **compose:** pin image name so Quadlet unit can find the built image ([d1cf27d](https://github.com/tmac1973/llama-toolchest/commit/d1cf27d4430a3f7f91a245f1dc1ea02b8b5969b1))
* **quant:** parse UD prefix and suffixes consistently, recognize MXFP4 ([feca9fc](https://github.com/tmac1973/llama-toolchest/commit/feca9fca0b2a7c3bab22d604a456492c93000896))
* **quant:** parse UD prefix and suffixes consistently, recognize MXFP4 ([3df08ab](https://github.com/tmac1973/llama-toolchest/commit/3df08ab9c14e0a5838c4c820e979217df915a12d))

## [2.10.0](https://github.com/tmac1973/llama-toolchest/compare/v2.9.0...v2.10.0) (2026-06-08)


### Features

* **mtp:** support gemma-4 separate MTP drafter heads ([9b9194b](https://github.com/tmac1973/llama-toolchest/commit/9b9194b7a5f3d9d2ffbff94fb9de108756fceea0))
* **mtp:** support gemma-4 separate MTP drafter heads ([3821601](https://github.com/tmac1973/llama-toolchest/commit/382160104ffd1f1e513c832873190f2997611457))


### Bug Fixes

* **vram:** model GQA + sliding-window attention and auxiliary files ([c9849e7](https://github.com/tmac1973/llama-toolchest/commit/c9849e78b8fa5370a79cfdd249eda52d689ae980))
* **vram:** model GQA + sliding-window attention and auxiliary files ([b8720eb](https://github.com/tmac1973/llama-toolchest/commit/b8720ebea55b1c51a0825cdf8924280915cf7182))

## [2.9.0](https://github.com/tmac1973/llama-toolchest/compare/v2.8.0...v2.9.0) (2026-06-06)


### Features

* **benchmark:** add fp16 and MTP overrides to batch job options ([492827c](https://github.com/tmac1973/llama-toolchest/commit/492827ce0623a55325daeb1f8166d642ae1fd5de))
* **benchmark:** add fp16 and MTP overrides to batch job options ([fa5a3f6](https://github.com/tmac1973/llama-toolchest/commit/fa5a3f6053b0179c3667664618a7f883bb45d1fd))

## [2.8.0](https://github.com/tmac1973/llama-toolchest/compare/v2.7.0...v2.8.0) (2026-05-29)


### Features

* **mmproj:** add toggle to skip vision projector without clearing path ([3ae429f](https://github.com/tmac1973/llama-toolchest/commit/3ae429f5d587267e51e2829849e31c5258fb1755))
* **mmproj:** add toggle to skip vision projector without clearing path ([44cbde3](https://github.com/tmac1973/llama-toolchest/commit/44cbde3dd82b1a6849f955221f9d905ba83dde58))

## [2.7.0](https://github.com/tmac1973/llama-toolchest/compare/v2.6.1...v2.7.0) (2026-05-29)


### Features

* **rocm:** add FP16 cuBLAS compute toggle and bump ROCm to 7.2.4 ([1f66bcd](https://github.com/tmac1973/llama-toolchest/commit/1f66bcde13c0e2db45ad48d7c7dd94efef964263))
* **rocm:** add FP16 cuBLAS compute toggle and bump ROCm to 7.2.4 ([c638f22](https://github.com/tmac1973/llama-toolchest/commit/c638f2240c4be8cbcf54229ae83ec9f41cb4840e))

## [2.6.1](https://github.com/tmac1973/llama-toolchest/compare/v2.6.0...v2.6.1) (2026-05-25)


### Bug Fixes

* **cuda:** pin libnccl-dev to installed libnccl2 version ([a12273f](https://github.com/tmac1973/llama-toolchest/commit/a12273fd9ee7a4fa92ed0edde81523d0c56632bf))
* **cuda:** pin libnccl-dev to installed libnccl2 version ([266bcad](https://github.com/tmac1973/llama-toolchest/commit/266bcadfe9a0bd18b31048409341e97f6fdb45c0))
* **tensor-split:** pass --fit off so model load doesn't abort ([4a05a38](https://github.com/tmac1973/llama-toolchest/commit/4a05a389a5b6092f0e9e216ccc00f296be0cd3ab))
* **tensor-split:** pass --fit off so model load doesn't abort ([bf032f6](https://github.com/tmac1973/llama-toolchest/commit/bf032f6523b22ffa2efdd3fceede931d83494850))

## [2.6.0](https://github.com/tmac1973/llama-toolchest/compare/v2.5.0...v2.6.0) (2026-05-25)


### Features

* **cuda:** install NCCL so tensor parallelism uses the optimized AllReduce ([6d30977](https://github.com/tmac1973/llama-toolchest/commit/6d309773669620619dace675afece67c963b5c69))
* **cuda:** install NCCL so tensor parallelism uses the optimized AllReduce ([4e3f2b8](https://github.com/tmac1973/llama-toolchest/commit/4e3f2b81723b0c0485f704a580bcf7ec08f71317))

## [2.5.0](https://github.com/tmac1973/llama-toolchest/compare/v2.4.0...v2.5.0) (2026-05-21)


### Features

* **presets:** scrape HuggingFace sampling parameters and surface as dropdown presets ([fb77608](https://github.com/tmac1973/llama-toolchest/commit/fb776086ffdd9ff53b97bebc70d8046ab40a9bc2))
* **presets:** scrape sampling parameters from HuggingFace and surface as dropdown presets ([79655f1](https://github.com/tmac1973/llama-toolchest/commit/79655f10b64ff1605a2757f41ab66bcac65025b8))

## [2.4.0](https://github.com/tmac1973/llama-toolchest/compare/v2.3.0...v2.4.0) (2026-05-17)


### Features

* **spec:** MTP + draft-resource flags, fix draft mode --spec-type ([a896a75](https://github.com/tmac1973/llama-toolchest/commit/a896a75cdf5bae89d79a07f7ad65c2cc710d28c7))
* **spec:** support MTP, draft-resource flags, and refresh draft mode for current llama.cpp ([b33f7e8](https://github.com/tmac1973/llama-toolchest/commit/b33f7e8daaa8f72abf38a30a427776f6b45046c1))

## [2.3.0](https://github.com/tmac1973/llama-toolchest/compare/v2.2.3...v2.3.0) (2026-05-13)


### Features

* **bench:** edit and re-run batch benchmark jobs ([466875e](https://github.com/tmac1973/llama-toolchest/commit/466875ec34dd4307aba77dfd95e810f3d2c13e39))
* **bench:** edit and re-run batch benchmark jobs ([009cf32](https://github.com/tmac1973/llama-toolchest/commit/009cf3214d2603f76b2c11a4ecd50c838c5f9a67))


### Bug Fixes

* **api:** distinguish live vs. pending restart-requiring fields in /info ([6142957](https://github.com/tmac1973/llama-toolchest/commit/614295780742da6b8f8a6038fd7561c22d7eebdd))
* **api:** report live vs. pending values for restart-requiring config fields ([0b30334](https://github.com/tmac1973/llama-toolchest/commit/0b3033406cc202ecdc2553bdeefaacb460fb6f29))
* **shutdown:** stop child llama-server in parallel with HTTP drain ([08e0f13](https://github.com/tmac1973/llama-toolchest/commit/08e0f1382f0edb7acf1e941bac133a178fbec534))

## [2.2.3](https://github.com/tmac1973/llama-toolchest/compare/v2.2.2...v2.2.3) (2026-05-11)


### Bug Fixes

* **api:** resolve default context_size in /api/models/{id}/info ([f6be200](https://github.com/tmac1973/llama-toolchest/commit/f6be200f33ed1e02fac51f75736a68371c69b3fd))
* **api:** resolve default context_size in model info endpoint ([551d01a](https://github.com/tmac1973/llama-toolchest/commit/551d01acdaca9d605db2877ab8dcc88e69e5b6d1))

## [2.2.2](https://github.com/tmac1973/llama-toolchest/compare/v2.2.1...v2.2.2) (2026-05-11)


### Bug Fixes

* **bench:** show build profile in comparison bar labels ([48c9f10](https://github.com/tmac1973/llama-toolchest/commit/48c9f10933e1757773dfd2ac820895eff0351901))
* **bench:** show build profile in comparison bar labels ([00d73a8](https://github.com/tmac1973/llama-toolchest/commit/00d73a8247def33b04f795c899eaada350dd2993))

## [2.2.1](https://github.com/tmac1973/llama-toolchest/compare/v2.2.0...v2.2.1) (2026-05-11)


### Bug Fixes

* **bench:** preserve cell-check selection across running-job polls ([d7c746b](https://github.com/tmac1973/llama-toolchest/commit/d7c746b78615cf8c572c651de033ff3b53ca9a89))
* **bench:** preserve cell-check selection across running-job polls ([7aa79e2](https://github.com/tmac1973/llama-toolchest/commit/7aa79e27c5ba627670fb81ddca80d4677fe8905a))

## [2.2.0](https://github.com/tmac1973/llama-toolchest/compare/v2.1.2...v2.2.0) (2026-05-10)


### Features

* **hf:** mark downloaded models and gate downloads by free disk space ([3f07aa2](https://github.com/tmac1973/llama-toolchest/commit/3f07aa230711f8740d33c35356f448f5dd42f2a4))
* **hf:** mark downloaded models and gate downloads by free disk space ([01b0af1](https://github.com/tmac1973/llama-toolchest/commit/01b0af181b26b01196a793e6c576c6492a5b6a22))

## [2.1.2](https://github.com/tmac1973/llama-toolchest/compare/v2.1.1...v2.1.2) (2026-05-09)


### Bug Fixes

* **api:** make /v1 and /api/models endpoints behave consistently ([b9519e9](https://github.com/tmac1973/llama-toolchest/commit/b9519e992a83d8d71deebc33d74c774854c227cc))
* **api:** make /v1 and /api/models endpoints behave consistently ([d1cc197](https://github.com/tmac1973/llama-toolchest/commit/d1cc197a671f525535ad6227964a6f573a2a8f58))

## [2.1.1](https://github.com/tmac1973/llama-toolchest/compare/v2.1.0...v2.1.1) (2026-05-09)


### Bug Fixes

* **benchmark:** forward HF_TOKEN and HF_HOME to llama-benchy ([376194c](https://github.com/tmac1973/llama-toolchest/commit/376194ce6c749962260f4c859890133a2421bd46))
* **setup:** install uv in container images for llama-benchy ([ea412fe](https://github.com/tmac1973/llama-toolchest/commit/ea412fe4a2a21c19479bb88e3371a7f2dddab6a2))
* **ui:** unique download progress slot IDs per HF model ([8d2073f](https://github.com/tmac1973/llama-toolchest/commit/8d2073f71330ea0872236686f477206bbe5284a4))
* **ui:** unique download progress slot IDs per HF model ([3f2e414](https://github.com/tmac1973/llama-toolchest/commit/3f2e414d4d3a9f453f671041baa41f26ac1b97b7))

## [2.1.0](https://github.com/tmac1973/llama-toolchest/compare/v2.0.0...v2.1.0) (2026-05-07)


### Features

* **setup:** auto-route up/down/logs and harden host cuda install ([bafbb11](https://github.com/tmac1973/llama-toolchest/commit/bafbb116bce7855f21303e1d3847965cc1199eed))
* **setup:** auto-route up/down/logs and harden host cuda install ([3585dcc](https://github.com/tmac1973/llama-toolchest/commit/3585dcc814dbd2ac03582c087a2a4785da445127))

## [2.0.0](https://github.com/tmac1973/llama-toolchest/compare/v1.9.3...v2.0.0) (2026-05-07)


### ⚠ BREAKING CHANGES

* **ui:** fold the single-run path into a 1-cell job builder (pass 7b)
* **benchmark:** drop llama-bench, rename presets to internal-*

### Features

* **api:** /api/benchmark-jobs endpoints + SSE progress + run filters ([8399d88](https://github.com/tmac1973/llama-toolchest/commit/8399d88c5b19979ff72a5da28e1814b77ded5022))
* **api+ui:** About Benchmarks modal renders live data from server ([952c5e4](https://github.com/tmac1973/llama-toolchest/commit/952c5e4750a9dcafe87b3a2be56e39c0f7ddeb8e))
* **api+ui:** full CSV (cells/summary) + JSON exports for runs and jobs ([874b449](https://github.com/tmac1973/llama-toolchest/commit/874b4492fc0050f0be42ee1f7df3fa6d1d5b69c7))
* **benchmark+ui:** build pre-flight guard, live job updates ([296a35f](https://github.com/tmac1973/llama-toolchest/commit/296a35f44e6ea6812ab3c7fbf060dc85230bb672))
* **benchmark:** drop llama-bench, rename presets to internal-* ([149ad5e](https://github.com/tmac1973/llama-toolchest/commit/149ad5e6ee87c0cbef77392a8b4fb7c934029e76))
* **benchmark:** integrate llama-benchy alongside existing presets ([3652c78](https://github.com/tmac1973/llama-toolchest/commit/3652c788d9121b82745f880876a25d44005a72a5))
* **benchmark:** job model + v2 storage envelope with v1→v2 migration ([4286591](https://github.com/tmac1973/llama-toolchest/commit/4286591235a32e626449b1a6ad8f5f15f262b0a9))
* **benchmark:** JobQueue with sequential per-cell orchestration ([9182c72](https://github.com/tmac1973/llama-toolchest/commit/9182c72e76582c0ec8cae30f9a52164899491095))
* **benchmark:** snapshot the active build on every run ([827570c](https://github.com/tmac1973/llama-toolchest/commit/827570c14addb60cdc70ee3f512990906d6c2504))
* **ui:** fold the single-run path into a 1-cell job builder (pass 7b) ([8e32975](https://github.com/tmac1973/llama-toolchest/commit/8e32975f684d54920cabbbff8db79489f65b0f8e))
* **ui:** jobs list, detail matrix, and new-job form (pass 7a) ([d4b1c15](https://github.com/tmac1973/llama-toolchest/commit/d4b1c15ddacba414156fa4c2b2ad01ad11d6396c))
* **ui:** override fields use dropdowns to match the model config form ([4d4c3e7](https://github.com/tmac1973/llama-toolchest/commit/4d4c3e751d0ee86a642a1926376f788fb562e5d6))
* **ui:** show model quant + preserve open cell-detail across job poll ([75405dc](https://github.com/tmac1973/llama-toolchest/commit/75405dc078e70f10a75c60a2ad6aad9936ea55a1))
* **ui:** wider model column, tooltips, build column, client-side sort ([70dbcbc](https://github.com/tmac1973/llama-toolchest/commit/70dbcbc094283b93d17ea08bea3180efe369cb8a))


### Bug Fixes

* **benchmark:** include sentencepiece + tiktoken in uvx environment ([113b081](https://github.com/tmac1973/llama-toolchest/commit/113b081f7d587cd3f96052d9fdfcaac3fe884a82))
* **setup:** host install summary reports the configured port ([43ef7e2](https://github.com/tmac1973/llama-toolchest/commit/43ef7e21e19b98555532efcf29928e91b9fc83b1))
* **ui:** drop list polling, push live updates via OOB swaps from detail ([319d2b6](https://github.com/tmac1973/llama-toolchest/commit/319d2b6c9926e2495676f00aee1812305573b4c2))
* **ui:** pivot compare details table — one row per run ([a2d7d94](https://github.com/tmac1973/llama-toolchest/commit/a2d7d947ecb00c24021af84067b8364b91ca3179))
* **ui:** re-fetch detail directly after list refresh, not via event trigger ([b9897c6](https://github.com/tmac1973/llama-toolchest/commit/b9897c6380e13d43019161f27ee6bfe37c84aa66))
* **ui:** remove redundant Benchmark Results section, scope bulk actions ([356a9d4](https://github.com/tmac1973/llama-toolchest/commit/356a9d4f501037a2c5d37ed50b18feffc24533b5))
* **ui:** show "f16" for default KV cache quant instead of dash/hidden ([4f8dc63](https://github.com/tmac1973/llama-toolchest/commit/4f8dc63ba2b4092293f0d527335bd2c9b1be38e3))
* **ui:** use htmx.ajax for compare swap so inline &lt;script&gt; runs ([45756cb](https://github.com/tmac1973/llama-toolchest/commit/45756cb77c5716e837aa48a1986897b219eef4f4))

## [1.9.3](https://github.com/tmac1973/llama-toolchest/compare/v1.9.2...v1.9.3) (2026-05-06)


### Bug Fixes

* **server:** restart picks up the latest active build, settings persist ([27aaa87](https://github.com/tmac1973/llama-toolchest/commit/27aaa870aefbee45054e186d192591bd1017c2ce))

## [1.9.2](https://github.com/tmac1973/llama-toolchest/compare/v1.9.1...v1.9.2) (2026-05-06)


### Bug Fixes

* **vram:** treat ctx_size=0 as the model's trained context, not 2048 ([d079a5e](https://github.com/tmac1973/llama-toolchest/commit/d079a5ed743d9194867bba6bdbad41c2e994c23c))

## [1.9.1](https://github.com/tmac1973/llama-toolchest/compare/v1.9.0...v1.9.1) (2026-05-06)


### Bug Fixes

* **config:** stop env-var leak that lost downloaded models ([ffbe58e](https://github.com/tmac1973/llama-toolchest/commit/ffbe58e8fd3c9aaf89bab7dc8d9be8c19174eff8))

## [1.9.0](https://github.com/tmac1973/llama-toolchest/compare/v1.8.0...v1.9.0) (2026-05-06)


### Features

* **models:** per-model parallel request slots ([6c25ebd](https://github.com/tmac1973/llama-toolchest/commit/6c25ebd5c4181cb7b6cf5006d53951384f52acb9))

## [1.8.0](https://github.com/tmac1973/llama-toolchest/compare/v1.7.1...v1.8.0) (2026-05-05)


### Features

* **browse:** add HuggingFace link icon to search results ([f686085](https://github.com/tmac1973/llama-toolchest/commit/f686085581311aef3b14f9f4fa970abf5373faf5))
* **models:** add HuggingFace link icon next to model name ([9d462fc](https://github.com/tmac1973/llama-toolchest/commit/9d462fc2d877dc143914981c74e89f98494b2956))

## [1.7.1](https://github.com/tmac1973/llama-toolchest/compare/v1.7.0...v1.7.1) (2026-05-05)


### Bug Fixes

* **benchmarks:** reattach progress UI when returning to the tab ([3df3f4f](https://github.com/tmac1973/llama-toolchest/commit/3df3f4fec28cc88143b8a7542c219c193f6840de))
* **monitor:** strip card/GPU prefix from rocm-smi device field ([0e701e7](https://github.com/tmac1973/llama-toolchest/commit/0e701e796f41f068a8cf72b442ea1729589ce77b))

## [1.7.0](https://github.com/tmac1973/llama-toolchest/compare/v1.6.0...v1.7.0) (2026-05-05)


### Features

* add deps command and SDK section in status --host ([f7ec150](https://github.com/tmac1973/llama-toolchest/commit/f7ec1505e3baf63d02099d4bada89a6dfda8cf1d))
* add migrate command for switching between container and host installs ([c090de2](https://github.com/tmac1973/llama-toolchest/commit/c090de2771c4a33c5df3a049219e839dbbcf5c87))
* **host:** support multi-backend SDK installs (--cuda/--rocm/--vulkan) ([c8d2a76](https://github.com/tmac1973/llama-toolchest/commit/c8d2a766697a762aff508064ef89bee12a6f7f6a))


### Bug Fixes

* emit mode-specific speculative decoding flags ([b769934](https://github.com/tmac1973/llama-toolchest/commit/b769934b7a453715494faf403bc971abf72bccb1))
* **host:** use glslc package on Debian instead of glslang-tools ([ab2d148](https://github.com/tmac1973/llama-toolchest/commit/ab2d148ace6b1cee4058c4f3ab6107080b598c99))
* **migrate:** translate mmproj_path/draft_model_path across the boundary ([a19eade](https://github.com/tmac1973/llama-toolchest/commit/a19eade8c11f3a9298234d07a3308309a7174033))

## [1.6.0](https://github.com/tmac1973/llama-toolchest/compare/v1.5.1...v1.6.0) (2026-05-05)


### Features

* redesign models tab as flat list of cards ([d82921b](https://github.com/tmac1973/llama-toolchest/commit/d82921ba0ebab7d24460da557872e888612eb8cb))
* restrict vulkan builds to host mode and expand vulkan deps ([b821347](https://github.com/tmac1973/llama-toolchest/commit/b82134715264e7f45488c767f62a6b1b76dfb83f))

## [1.5.1](https://github.com/tmac1973/llama-toolchest/compare/v1.5.0...v1.5.1) (2026-05-04)


### Bug Fixes

* auto-refresh model and build lists after state changes ([e7e9859](https://github.com/tmac1973/llama-toolchest/commit/e7e9859daa61d3f0d00980041c3b8d361e30f2b5))

## [1.5.0](https://github.com/tmac1973/llama-toolchest/compare/v1.4.2...v1.5.0) (2026-05-01)


### Features

* GPU allocation map uses peak VRAM (weights + KV cache) ([728c8e5](https://github.com/tmac1973/llama-toolchest/commit/728c8e5131bdf3caaea964a7d64c0b019ce56464))

## [1.4.2](https://github.com/tmac1973/llama-toolchest/compare/v1.4.1...v1.4.2) (2026-05-01)


### Bug Fixes

* server log Clear button now drops the buffered history ([280d3b4](https://github.com/tmac1973/llama-toolchest/commit/280d3b49ff57efedd32c001a509d398be13427b5))

## [1.4.1](https://github.com/tmac1973/llama-toolchest/compare/v1.4.0...v1.4.1) (2026-05-01)


### Bug Fixes

* dashboard "restart needed" false-positive and Available Models layout ([47bccff](https://github.com/tmac1973/llama-toolchest/commit/47bccffa78c4b76e33534580308cc00b163967b4))

## [1.4.0](https://github.com/tmac1973/llama-toolchest/compare/v1.3.0...v1.4.0) (2026-04-30)


### Features

* setup.sh quick now upgrades the package without rebuilding the image ([b83e6f2](https://github.com/tmac1973/llama-toolchest/commit/b83e6f2cf6a9debeb8c99f288bc965b509a65c71))

## [1.3.0](https://github.com/tmac1973/llama-toolchest/compare/v1.2.1...v1.3.0) (2026-04-30)


### Features

* show version in sidebar under "Inference Manager" ([e3b1235](https://github.com/tmac1973/llama-toolchest/commit/e3b1235739661d76a70c0ed95929c5a42ce223e7))


### Bug Fixes

* model config: don't reset speculative decoding fields on every save ([795e2b2](https://github.com/tmac1973/llama-toolchest/commit/795e2b2acf4b8b46cd0570a68fc40363f4b1a824))

## [1.2.1](https://github.com/tmac1973/llama-toolchest/compare/v1.2.0...v1.2.1) (2026-04-30)


### Bug Fixes

* don't warn about port conflicts caused by our own container ([2f71f95](https://github.com/tmac1973/llama-toolchest/commit/2f71f958e719d8e0f239b5ae66b1f3261abaeae1))
* equalize Info/Delete button heights on Builds page ([9f0ab74](https://github.com/tmac1973/llama-toolchest/commit/9f0ab74d8c858bc6d9faa7b8f86440ffbffb779b))
* migrate_legacy_volume removes the pre-rename container too ([cbea639](https://github.com/tmac1973/llama-toolchest/commit/cbea639349800a699fd2cbcc597ba7aaab4d41cc))
* portable container-existence check (Docker compatibility) ([b3327d0](https://github.com/tmac1973/llama-toolchest/commit/b3327d005c0f85da562a331239d10ca6b68591dc))
* silence Compose warnings on migrated install ([5bf3fe6](https://github.com/tmac1973/llama-toolchest/commit/5bf3fe652ec09f0a0d6cb6dfcf0d66c25c03156a))

## [1.2.0](https://github.com/tmac1973/llama-toolchest/compare/v1.1.0...v1.2.0) (2026-04-30)


### Features

* editable models directory in Settings ([05a2637](https://github.com/tmac1973/llama-toolchest/commit/05a2637f3a3127624532fc244e020065e5416363))


### Bug Fixes

* detect distro family before host install dispatch ([ded3367](https://github.com/tmac1973/llama-toolchest/commit/ded3367550051bf5047a0f27dda9994dbafdcd5f))
* drop unused openblas Recommends from package ([c7e8675](https://github.com/tmac1973/llama-toolchest/commit/c7e8675244c1057bb327fcbdcca7ba692acbf61a))

## [1.1.0](https://github.com/tmac1973/llama-toolchest/compare/v1.0.0...v1.1.0) (2026-04-29)


### Features

* --host install now defaults to fetching released .deb/.rpm ([49c40f6](https://github.com/tmac1973/llama-toolchest/commit/49c40f658a33caa09361f9eacc2fd4633b8d72e5))
* Dockerfiles default to installing released package ([21572e2](https://github.com/tmac1973/llama-toolchest/commit/21572e2765ae9cf6247dfcbea00ad1c07b8558c0))

## 1.0.0 (2026-04-29)


### ⚠ BREAKING CHANGES

* Existing container deployments must run ./setup.sh rebuild to migrate the llamactl-data volume to llama-toolchest-data; .env files using LLAMACTL_* are auto-rewritten to LLAMA_TOOLCHEST_*.

### Features

* containerless host install and rename to llama-toolchest ([52e5c46](https://github.com/tmac1973/llama-toolchest/commit/52e5c46f238d89ab8019ba209845ea9474daa7f2))
