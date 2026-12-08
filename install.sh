#!/bin/sh
# Instala a Veronica a partir da última versão publicada no GitHub.
# Não usa sudo. Pasta de destino: ~/.local/bin (ou VERONICA_INSTALL_DIR).
set -eu

fail() {
	echo "erro: $*" >&2
	exit 1
}

# Tudo numa função: um download pela metade deste arquivo não executa nada.
main() {
	base=${VERONICA_DOWNLOAD_BASE:-https://github.com/lucas-dev3/veronica/releases/latest/download}
	dir=${VERONICA_INSTALL_DIR:-$HOME/.local/bin}

	case "$(uname -s)" in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) fail "sistema não suportado: $(uname -s) (no Windows, rode dentro do WSL)" ;;
	esac
	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) fail "processador não suportado: $(uname -m)" ;;
	esac
	asset=veronica_${os}_${arch}

	command -v curl >/dev/null 2>&1 || fail "instale o curl"
	if command -v sha256sum >/dev/null 2>&1; then
		sum() { sha256sum "$1" | cut -d ' ' -f 1; }
	elif command -v shasum >/dev/null 2>&1; then
		sum() { shasum -a 256 "$1" | cut -d ' ' -f 1; }
	else
		fail "não encontrei sha256sum nem shasum para conferir o download"
	fi

	mkdir -p "$dir"
	tmp=$(mktemp "$dir/.veronica-install.XXXXXX")
	sums=$(mktemp)
	trap 'rm -f "$tmp" "$sums"' EXIT
	trap 'exit 1' INT TERM

	echo "Baixando $asset..."
	curl -fsSL -o "$sums" "$base/SHA256SUMS" || fail "não foi possível baixar de $base"
	curl -fsSL -o "$tmp" "$base/$asset" || fail "não foi possível baixar de $base"

	want=$(awk -v name="$asset" '$2 == name || $2 == "*" name { print $1; exit }' "$sums")
	[ -n "$want" ] || fail "a versão publicada não tem programa para este computador ($asset)"
	[ "$(sum "$tmp")" = "$want" ] || fail "o arquivo baixado não confere com o publicado (SHA256)"

	chmod 755 "$tmp"
	version=$("$tmp" --version) || fail "o programa baixado não abriu"

	# Cópia à parte e troca de nome: a anterior pode estar aberta, ou ser o
	# mesmo arquivo da atual depois de uma atualização interrompida.
	# Só guarda uma versão diferente da nova e que abre.
	if [ -f "$dir/veronica" ] && ! cmp -s "$tmp" "$dir/veronica" && "$dir/veronica" --version >/dev/null 2>&1; then
		old=$(mktemp "$dir/.veronica-install.XXXXXX")
		cp -p "$dir/veronica" "$old"
		rm -f "$dir/veronica.anterior"
		mv -f "$old" "$dir/veronica.anterior"
	fi
	mv -f "$tmp" "$dir/veronica"
	echo "Instalado: $version em $dir/veronica"

	case ":$PATH:" in
	*":$dir:"*) echo "Para abrir: veronica" ;;
	*)
		echo
		echo "A pasta $dir não está no seu PATH. Acrescente-a com:"
		case "${SHELL:-}" in
		*/fish) echo "  fish_add_path $dir" ;;
		*)
			case "${SHELL:-}" in
			*/zsh) rc='~/.zshrc' ;;
			*/bash) if [ "$os" = darwin ]; then rc='~/.bash_profile'; else rc='~/.bashrc'; fi ;;
			*) rc='~/.profile' ;;
			esac
			echo "  echo 'export PATH=\"$dir:\$PATH\"' >> $rc"
			;;
		esac
		echo "Depois abra um terminal novo e rode: veronica"
		;;
	esac
}

main "$@"
