#!/bin/sh
# Keep CLI-only dependencies outside the application module.
set -eu
module=github.com/vivaui/viva
version=$(go list -m -f '{{.Version}}' "$module")
go install "$module/cmd/viva@$version"
