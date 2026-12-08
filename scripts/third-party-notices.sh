#!/bin/sh
# Rebuilds THIRD_PARTY_NOTICES from the modules linked into the program.
# Run from the repository root after changing dependencies.
set -eu
out=THIRD_PARTY_NOTICES
mods=$(mktemp)
trap 'rm -f "$mods"' EXIT
for os in linux darwin; do
	GOOS=$os go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/veronica
done | LC_ALL=C sort -u >"$mods"
{
	echo "Veronica inclui o código das bibliotecas abaixo, cada uma com a sua licença."
	printf '\n================ Go (biblioteca padrão e runtime) ================\n\n'
	cat "$(go env GOROOT)/LICENSE"
	while read -r path version dir; do
		files=$(ls "$dir" | grep -iE '^(licen[sc]e|copying|notice)' || true)
		if [ -z "$files" ]; then
			echo "sem arquivo de licença: $path" >&2
			exit 1
		fi
		printf '\n================ %s %s ================\n' "$path" "$version"
		for f in $files; do
			printf '\n'
			cat "$dir/$f"
		done
	done <"$mods"
} >"$out"
