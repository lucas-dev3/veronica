#!/bin/sh
# Instala o app da Veronica no Linux ou no Mac, a partir da última versão
# publicada no GitHub. Não usa sudo. No Windows, baixe o instalador .exe na
# página de versões.
set -eu

fail() {
	echo "erro: $*" >&2
	exit 1
}

# Tudo numa função: um download pela metade deste arquivo não executa nada.
main() {
	base=${VERONICA_DOWNLOAD_BASE:-https://github.com/lucas-dev3/veronica/releases/latest/download}
	case "$(uname -s)" in
	Linux)
		[ "$(uname -m)" = x86_64 ] || fail "por enquanto há app só para Linux x86_64"
		asset=Veronica-linux-x86_64.AppImage
		;;
	Darwin) asset=Veronica-macos.app.tar.gz ;;
	*) fail "sistema não suportado: $(uname -s)" ;;
	esac

	command -v curl >/dev/null 2>&1 || fail "instale o curl"
	if command -v sha256sum >/dev/null 2>&1; then
		sum() { sha256sum "$1" | cut -d ' ' -f 1; }
	elif command -v shasum >/dev/null 2>&1; then
		sum() { shasum -a 256 "$1" | cut -d ' ' -f 1; }
	else
		fail "não encontrei sha256sum nem shasum para conferir o download"
	fi

	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	trap 'exit 1' INT TERM

	echo "Baixando $asset..."
	curl -fsSL -o "$tmp/SHA256SUMS" "$base/SHA256SUMS" || fail "não foi possível baixar de $base"
	curl -fsSL -o "$tmp/$asset" "$base/$asset" || fail "não foi possível baixar de $base"
	want=$(awk -v name="$asset" '$2 == name || $2 == "*" name { print $1; exit }' "$tmp/SHA256SUMS")
	[ -n "$want" ] || fail "a versão publicada não tem programa para este computador ($asset)"
	[ "$(sum "$tmp/$asset")" = "$want" ] || fail "o arquivo baixado não confere com o publicado (SHA256)"

	if [ "$asset" = Veronica-macos.app.tar.gz ]; then
		dir=${VERONICA_INSTALL_DIR:-$HOME/Applications}
		mkdir -p "$dir"
		tar -xzf "$tmp/$asset" -C "$tmp"
		rm -rf "$dir/Veronica.app"
		mv "$tmp/Veronica.app" "$dir/"
		echo "Instalado em $dir/Veronica.app"
	else
		dir=${VERONICA_INSTALL_DIR:-$HOME/.local/bin}
		mkdir -p "$dir"
		chmod 755 "$tmp/$asset"
		# Troca de nome: a versão anterior pode estar aberta.
		mv -f "$tmp/$asset" "$dir/veronica"
		echo "Instalado em $dir/veronica"
		case ":$PATH:" in
		*":$dir:"*) echo "Para abrir: veronica" ;;
		*) echo "Para abrir: $dir/veronica (a pasta não está no seu PATH)" ;;
		esac
	fi
}

main "$@"
