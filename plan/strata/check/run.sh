#!/bin/bash
# Checks Strata's image on this machine, without llama-toolchest. See README.md.
set -euo pipefail

usage() {
	cat <<'TXT'
usage: run.sh [options]
  --image TAG          tag of ghcr.io/niko1221/strata, or a full name (default 0.2.44-cuda13)
  --engine NAME        docker or podman (default: the first one that is here)
  --gpu N              number of the card (default 0)
  --build NAME         ud-iq3_xxs, ud-iq4_xs, ud-q4_k_xl, compact, balanced, ultra or glimmer-iq3_s;
                       more than one --build is possible (default: two builds that fit the NVIDIA card)
  --context N          tokens, for both engines (default 131072)
  --long-prompt N      tokens of the long prompt (default 100000, or 75% of the context when that is less)
  --dir FOLDER         files and results (default ~/strata-check)
  --have FOLDER        a folder with models; files that are there are not downloaded again
  --runs N             runs for each speed (default 3; 0 measures no speed)
  --llama-image NAME   image for the comparison (default ghcr.io/ggml-org/llama.cpp:server-cuda13 or server-rocm)
  --env NAME=VALUE     a setting for Strata, for example to test a workaround; more than one is possible
  --no-llama           no comparison with llama.cpp
TXT
}

image=0.2.44-cuda13 engine="" gpu=0 context=131072 long=0 dir=$HOME/strata-check have="" runs=3 llama="" compare=1
builds=()
strata_env=()
while [ $# -gt 0 ]; do
	case $1 in
	--no-llama) compare=0; shift; continue ;;
	-h | --help) usage; exit 0 ;;
	--image | --engine | --gpu | --build | --context | --long-prompt | --dir | --have | --runs | --llama-image | --env)
		[ $# -ge 2 ] || { echo "$1 needs a value" >&2; exit 2; } ;;
	*) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
	esac
	case $1 in
	--image) image=$2 ;;
	--engine) engine=$2 ;;
	--gpu) gpu=$2 ;;
	--build) builds+=("$2") ;;
	--context) context=$2 ;;
	--long-prompt) long=$2 ;;
	--dir) dir=$2 ;;
	--have) have=$2 ;;
	--runs) runs=$2 ;;
	--llama-image) llama=$2 ;;
	--env) strata_env+=(-e "$2") ;;
	esac
	shift 2
done

if [ -z "$engine" ]; then
	engine=$(command -v docker podman | head -1 | xargs -r basename) || true
	[ -n "$engine" ] || { echo "this machine has no docker and no podman" >&2; exit 1; }
fi
case $image in */*) ;; *) image=ghcr.io/niko1221/strata:$image ;; esac
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$dir"
dir=$(cd "$dir" && pwd)
[ -z "$have" ] || have=$(cd "$have" && pwd)

label=strata-check
network=strata-check
cleanup() {
	local ids
	ids=$("$engine" ps -aq --filter "label=$label")
	# shellcheck disable=SC2086 # one word for each container
	[ -z "$ids" ] || "$engine" rm -f $ids >/dev/null
	ids=$("$engine" network ls -q --filter "label=$label")
	# shellcheck disable=SC2086
	[ -z "$ids" ] || "$engine" network rm $ids >/dev/null
}
# The first call removes what a stopped run left.
cleanup
trap cleanup EXIT
trap 'exit 130' INT TERM

# The limits of the plan: no capabilities, no new privileges, a limited number of
# processes, and a root that is read-only.
common=(--label "$label" --security-opt label=disable --cap-drop ALL --security-opt no-new-privileges --pids-limit 2048
	--tmpfs '/tmp:rw,size=1g' --tmpfs '/run:rw,size=16m' -v "$here:/check:ro" -v "$dir:/work")
[ -z "$have" ] || common+=(-v "$have:/have:ro")
rootless=false
[ "$engine" != podman ] || rootless=$(podman info --format '{{.Host.Security.Rootless}}')
# In rootless Podman, root in the container is this user on the host.
[ "$rootless" = true ] || common+=(--user "$(id -u):$(id -g)")

readonly_root=(--read-only)
card=()
prepare_gpu=0
case $image in
*rocm*)
	card=(--device /dev/kfd --device /dev/dri)
	if [ "$rootless" = true ]; then
		card+=(--group-add keep-groups)
	else
		for g in $(stat -c %g /dev/kfd /dev/dri/renderD* | sort -u); do card+=(--group-add "$g"); done
	fi
	# The cards in the order of the kernel driver, which is also Strata's order.
	uid=$(for p in $(printf '%s\n' /sys/class/kfd/kfd/topology/nodes/*/properties | sort -V); do
		awk '$1 == "simd_count" && $2 > 0 { gpu = 1 } $1 == "unique_id" { id = $2 } END { if (gpu) print id }' "$p"
	done | sed -n "$((gpu + 1))p")
	[ -n "$uid" ] || { echo "there is no Radeon card $gpu" >&2; exit 1; }
	card+=(-e "ROCR_VISIBLE_DEVICES=GPU-$(printf %016x "$uid")")
	# Strata reads all Radeon cards from /sys, so prepare needs the card's number.
	prepare_gpu=$gpu
	: "${llama:=ghcr.io/ggml-org/llama.cpp:server-rocm}"
	[ ${#builds[@]} -gt 0 ] || { echo "give a --build for a Radeon card" >&2; exit 2; }
	;;
*)
	mib=$(nvidia-smi -i "$gpu" --query-gpu=memory.total --format=csv,noheader,nounits)
	cdi=$engine
	[ "$engine" != docker ] || cdi=$(docker info --format '{{if .CDISpecDirs}}cdi{{end}}')
	if [ -n "$cdi" ] && compgen -G '/etc/cdi/*nvidia*' '/var/run/cdi/*nvidia*' >/dev/null; then
		card=(--device "nvidia.com/gpu=$gpu")
	elif [ "$engine" = podman ]; then
		echo "Podman needs a CDI file: sudo nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml" >&2
		exit 1
	else
		card=(--gpus "device=$gpu")
	fi
	# The toolkit's hooks write into the container's root, and crun makes it read-only before that.
	[ "$engine" != podman ] || readonly_root=()
	: "${llama:=ghcr.io/ggml-org/llama.cpp:server-cuda13}"
	if [ ${#builds[@]} -eq 0 ]; then
		if [ "$mib" -ge 23000 ]; then builds=(ud-iq4_xs balanced); else builds=(ud-iq3_xxs compact); fi
	fi
	;;
esac

seed=$(date +%s)
inside() { # inside "container options" step options...
	local -n options=$1
	shift
	"$engine" run --rm "${common[@]}" "${options[@]}" --entrypoint /usr/bin/tini "$image" -- \
		/opt/strata/terminal/python/bin/python3 -I /check/inside.py "$@" --context "$context" --seed "$seed"
}
# shellcheck disable=SC2034 # used by name in inside()
net_files=(--read-only)
# shellcheck disable=SC2034
no_gpu=(--read-only --network none)
# shellcheck disable=SC2034
server=("${readonly_root[@]}" "${card[@]}" "${strata_env[@]}" --network "$network" --ulimit memlock=-1:-1 --shm-size 2g --stop-timeout 60)

echo "image: $image, engine: $engine, card: $gpu, GPU option: ${card[*]:0:2}, builds: ${builds[*]}, settings: ${strata_env[*]:-none}"
# Before the large downloads: can a container use the card?
case $image in
*rocm*) ;;
*)
	"$engine" run --rm "${card[@]}" --entrypoint nvidia-smi "$image" -L >/dev/null || {
		echo "a container cannot use the card: is the NVIDIA Container Toolkit installed?" >&2
		exit 1
	}
	;;
esac
"$engine" network create --internal --label "$label" "$network" >/dev/null
rm -f "$dir/result.json"

for build in "${builds[@]}"; do
	echo "== $build: files"
	files=(files --build "$build")
	[ -z "$have" ] || files+=(--have /have)
	inside net_files "${files[@]}"

	echo "== $build: Strata"
	inside server strata --build "$build" --gpu "$prepare_gpu" --offline --long-prompt "$long" --runs "$runs"
	echo "== $build: prepare without a GPU"
	inside no_gpu nogpu --build "$build"

	case $build in ud-*) ;; *) continue ;; esac
	[ "$compare" = 1 ] && [ "$runs" -gt 0 ] || continue
	model=$(cd "$dir/links/$build" && printf '%s\n' *-00001-of-*.gguf)
	# NVIDIA_DISABLE_REQUIRE: the image asks for a driver with CUDA 13.5, but it runs with driver 580 too.
	for kv in q8_0 f16; do
		# llama.cpp's own fit keeps 1 GiB of the card free, and moves experts to the
		# CPU for it. So the first try has the whole model on the card.
		for place in "--fit off -ngl all" "--fit on"; do
			echo "== $build: llama.cpp, KV cache $kv, $place"
			label_of=llama.cpp-$kv log=$dir/logs/llama-$build-$kv.txt
			[ "$place" != "--fit on" ] || label_of+=-fit log=${log%.txt}-fit.txt
			# shellcheck disable=SC2086 # the place is several options
			"$engine" run -d --name strata-check-llama "${common[@]}" "${card[@]}" -e NVIDIA_DISABLE_REQUIRE=1 --network "$network" --ulimit memlock=-1:-1 \
				--entrypoint /app/llama-server "$llama" --host 0.0.0.0 --port 8080 -m "/work/links/$build/$model" \
				--mmproj "/work/links/$build/mmproj-BF16.gguf" -c "$context" -np 1 -b 2048 -ub 1024 -fa on -ctk "$kv" -ctv "$kv" $place \
				--jinja --spec-type draft-mtp,ngram-map-k --spec-draft-n-max 3 --spec-ngram-map-k-size-n 6 --spec-ngram-map-k-size-m 48 \
				--spec-ngram-map-k-min-hits 1 >/dev/null
			for _ in $(seq 300); do
				[ "$("$engine" inspect -f '{{.State.Running}}' strata-check-llama)" = true ] || break
				! grep -q 'model loaded' < <("$engine" logs strata-check-llama 2>&1) || break
				sleep 2
			done
			loaded=$("$engine" inspect -f '{{.State.Running}}' strata-check-llama)
			if [ "$loaded" = true ]; then
				inside server speed --build "$build" --url http://strata-check-llama:8080 --label "$label_of" --runs "$runs" || true
			fi
			"$engine" logs strata-check-llama >"$log" 2>&1
			"$engine" rm -f strata-check-llama >/dev/null
			[ "$loaded" != true ] || break
			echo "llama.cpp ended while it loaded the model:"
			tail -5 "$log"
		done
	done
done

echo "== results in $dir/result.json"
inside no_gpu report
