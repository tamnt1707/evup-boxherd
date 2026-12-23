#!/bin/sh
# Stands in for Claude Code's installer: puts the fake claude where the real one goes.
set -eu
mkdir -p "$HOME/.local/bin"
cp /opt/fakeclaude.sh "$HOME/.local/bin/claude"
