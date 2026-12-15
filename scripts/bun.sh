#!/usr/bin/env bash
# Copyright (c) 2026 叫我Paul就好
# SPDX-License-Identifier: MIT
set -euo pipefail

repo_root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
pinned_version="$(<"$repo_root/.bun-version")"

if [[ "$(bun --version)" == "$pinned_version" ]]; then
  exec bun "$@"
fi

exec bunx --package "bun@$pinned_version" bun "$@"
