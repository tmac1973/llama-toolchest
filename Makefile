.PHONY: build agent run dev start stop restart clean \
       docker docker-rebuild docker-compose-up docker-compose-down docker-compose-logs \
       package package-snapshot scrape-sampling-presets

PID_FILE = bin/llama-toolchest.pid

# Auto-detect GPU vendor (override with: make docker-rebuild GPU=cuda)
GPU ?= $(shell ./setup.sh detect 2>/dev/null || echo "rocm")
COMPOSE_FILE = docker-compose.$(GPU).yml

# Local development
build:
	go build -o bin/llama-toolchest ./cmd/llama-toolchest
	go build -o bin/agent ./cmd/agent

agent:
	go build -o bin/agent ./cmd/agent

run: build
	./bin/llama-toolchest --config config.yaml

dev:
	go run ./cmd/llama-toolchest --config config.yaml

start: build
	@echo "Starting llama-toolchest..."
	@./bin/llama-toolchest --config config.yaml & echo $$! > $(PID_FILE)
	@echo "PID $$(cat $(PID_FILE)) written to $(PID_FILE)"

stop:
	@if [ -f $(PID_FILE) ]; then \
		kill $$(cat $(PID_FILE)) 2>/dev/null && echo "Stopped PID $$(cat $(PID_FILE))" || true; \
		rm -f $(PID_FILE); \
	fi
	@PID=$$(lsof -ti:3000 2>/dev/null) && kill $$PID 2>/dev/null && echo "Killed process $$PID on :3000" || true

restart: stop start

clean: stop
	rm -rf bin/

# Container builds (vendor-aware)
docker:
	docker compose -f $(COMPOSE_FILE) build

docker-rebuild:
	docker compose -f $(COMPOSE_FILE) down
	docker compose -f $(COMPOSE_FILE) build --no-cache
	docker compose -f $(COMPOSE_FILE) up -d

docker-compose-up:
	docker compose -f $(COMPOSE_FILE) up -d

docker-compose-down:
	docker compose -f $(COMPOSE_FILE) down

docker-compose-logs:
	docker compose -f $(COMPOSE_FILE) logs -f

# Release packaging via GoReleaser. `package-snapshot` builds dist/ artifacts
# from the current commit without publishing — used by the dev container
# rebuild flow and for verifying the release config before tagging.
# `package` is reserved for the CI workflow (it expects a clean tag);
# locally you almost always want package-snapshot.
package-snapshot:
	goreleaser release --snapshot --clean --skip=publish

package:
	goreleaser release --clean

# Refresh internal/models/sampling_presets_data.go by scraping HuggingFace.
# The generated file is committed — run this manually when you want to pull
# in new presets (e.g. after a popular model release).
scrape-sampling-presets:
	go run ./scripts/scrape-sampling-presets

# Refresh the sd-server recipe snapshot built into llama-toolchest
# (internal/generation/sdrecipes) from a stable-diffusion.cpp checkout:
#   make update-sd-recipes SD=~/.local/share/llama-toolchest/stable-diffusion.cpp
# The copied files are committed. Run it when upstream adds recipes.
.PHONY: update-sd-recipes
update-sd-recipes:
	@test -n "$(SD)" || { echo "usage: make update-sd-recipes SD=<stable-diffusion.cpp checkout>"; exit 2; }
	go run ./scripts/update-sd-recipes $(SD)

# Fails and names the files when Go code is not formatted. To format them:
# gofmt -w <files>
.PHONY: fmt-check
fmt-check:
	@files="$$(git ls-files -z '*.go' | xargs -0 gofmt -l)" || exit 1; \
	if [ -n "$$files" ]; then printf 'not formatted with gofmt:\n%s\n' "$$files"; exit 1; fi

# Runs the tests of internal/api in parts at the same time. That takes one
# or two minutes; `go test ./internal/api` takes 6 to 10. RACE=1 turns the
# race detector on. The other packages are fast with plain `go test`.
.PHONY: api-test
api-test:
	scripts/go-test-api-parts.sh $(if $(RACE),-race)

# Runs the page JavaScript that is worth executing — the benchmark job
# form's parameter controls, and the visualization's metric filter —
# against a DOM stub. Part of `go test ./...`, but skipped when node is
# missing; this target fails loudly instead, so CI can't quietly lose the
# coverage. Every JS test is named Test…JS, so a new one runs here with
# no list to update.
.PHONY: js-test
js-test:
	@command -v node >/dev/null || { echo "node is required for js-test"; exit 1; }
	go test ./internal/api/ -run 'JS$$' -v

# Plain-bash tests for the installer libraries in scripts/lib/ (scope and
# path helpers, version and port parsing, package name choice, migration
# config rewrite). System commands are replaced with shell functions, so
# this changes nothing on the machine. Prints "ALL PASS" on success.
.PHONY: installer-test
installer-test:
	bash scripts/test-lib.sh

# The documentation site (docs/, zensical.toml). Zensical is a Python tool, so
# it goes in its own virtual environment, .venv-docs, at the version that
# docs/requirements.txt pins. `make docs` builds the site into site/ and fails
# on a broken link or anchor, as the docs workflow does. `make docs-serve`
# shows it on a local address and rebuilds on every change.
DOCS_VENV = .venv-docs

$(DOCS_VENV)/bin/zensical: docs/requirements.txt
	python3 -m venv $(DOCS_VENV)
	$(DOCS_VENV)/bin/pip install -q -r docs/requirements.txt
	touch $@

.PHONY: docs-venv docs docs-serve
docs-venv: $(DOCS_VENV)/bin/zensical

docs: $(DOCS_VENV)/bin/zensical
	$(DOCS_VENV)/bin/zensical build --clean --strict

docs-serve: $(DOCS_VENV)/bin/zensical
	$(DOCS_VENV)/bin/zensical serve
