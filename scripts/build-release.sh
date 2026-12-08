#!/bin/sh
# Monta os arquivos de uma versão: os quatro programas, as somas SHA256 e as
# licenças. Rode na raiz, com a tag no commit atual e a pasta de saída fora do
# repositório (dentro dele a versão sairia marcada como modificada).
set -eu
tag=$1
out=$2
module=github.com/lucas-dev3/veronica

mkdir -p "$out"
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
	os=${target%/*}
	arch=${target#*/}
	file="$out/veronica_${os}_${arch}"
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags="-s -w" -o "$file" ./cmd/veronica
	# É essa versão que o programa usa para saber se há outra mais nova.
	got=$(go version -m "$file" | awk -v m="$module" '$1 == "mod" && $2 == m { print $3 }')
	if [ "$got" != "$tag" ]; then
		echo "erro: $file saiu como versão '$got', e não '$tag'" >&2
		exit 1
	fi
done
(cd "$out" && sha256sum veronica_* >SHA256SUMS)
cp LICENSE THIRD_PARTY_NOTICES "$out/"
