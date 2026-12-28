FROM ubuntu:26.04

# renovate: datasource=golang-version depName=go
ARG GO_VERSION=1.24.4

ENV DEBIAN_FRONTEND=noninteractive
ENV GOPATH=/root/go
ENV PATH=/usr/local/go/bin:/root/go/bin:$PATH

# Base tooling.
#
# valgrind is not a convenience here: CORELIB_PLAN §10 requires
# bench/run_callgrind.sh (instructions/op, Callgrind Ir/op) and §13 requires the
# bench tools to be *runnable*, while BENCH_SPEC has the central harness build
# this implementation in this very container. The package also ships
# callgrind_annotate, which bench/profile.sh needs. bench_env_test.go pins the
# link between what the bench scripts require and what is installed here.
RUN apt-get update && apt-get install -y --no-install-recommends \
        ca-certificates \
        curl \
        ripgrep \
        fd-find \
        jq \
        shellcheck \
        shfmt \
        xxd \
        wget \
        git \
        build-essential \
        gnupg \
        valgrind \
    && rm -rf /var/lib/apt/lists/*

# Go toolchain
RUN ARCH="$(dpkg --print-architecture)" \
    && curl -fsSL "https://go.dev/dl/go${GO_VERSION}.linux-${ARCH}.tar.gz" -o /tmp/go.tar.gz \
    && tar -C /usr/local -xzf /tmp/go.tar.gz \
    && rm /tmp/go.tar.gz

# Node.js (LTS) for Claude Code
RUN curl -fsSL https://deb.nodesource.com/setup_lts.x | bash - \
    && apt-get install -y --no-install-recommends nodejs \
    && rm -rf /var/lib/apt/lists/*

# Claude Code
RUN npm install -g @anthropic-ai/claude-code

# GitHub CLI (gh) — installed from GitHub's official apt repository
RUN mkdir -p -m 755 /etc/apt/keyrings \
    && curl -fsSL https://cli.github.com/packages/githubcli-archive-keyring.gpg \
       -o /etc/apt/keyrings/githubcli-archive-keyring.gpg \
    && chmod go+r /etc/apt/keyrings/githubcli-archive-keyring.gpg \
    && echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/githubcli-archive-keyring.gpg] https://cli.github.com/packages stable main" \
       > /etc/apt/sources.list.d/github-cli.list \
    && apt-get update \
    && apt-get install -y --no-install-recommends gh \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /workspace

CMD ["/bin/bash"]
