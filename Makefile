PREFIX ?= $(HOME)/.local
GOFLAGS ?=

.PHONY: build install install-skills test run demo clean fmt cloud-deploy

build:
	go build $(GOFLAGS) -o bin/stage ./cmd/stage

install: build
	install -d $(PREFIX)/bin
	install -m 755 bin/stage $(PREFIX)/bin/stage
	@echo "installed $(PREFIX)/bin/stage"
	@echo "next: make install-skills"

install-skills:
	@set -e; \
	skill="$(CURDIR)/plugin/skills/agent-stage"; \
	for dir in "$(HOME)/.grok/skills" "$(HOME)/.claude/skills" "$(HOME)/.cursor/skills" "$(HOME)/.codex/skills"; do \
	  parent=$$(dirname "$$dir"); \
	  if [ -d "$$parent" ]; then \
	    mkdir -p "$$dir"; \
	    ln -sfn "$$skill" "$$dir/agent-stage"; \
	    echo "linked $$dir/agent-stage"; \
	  fi; \
	done
	@echo "Grok plugin:   grok plugin marketplace add $(CURDIR) && grok plugin install agent-stage --trust"
	@echo "Claude plugin: claude plugin marketplace add $(CURDIR) && claude plugin install agent-stage"

test:
	go test ./...

run: build
	./bin/stage serve --open

demo: build
	./bin/stage demo --open

fmt:
	gofmt -w ./cmd ./internal

cloud-deploy:
	sh scripts/cloud-deploy.sh

clean:
	rm -rf bin
