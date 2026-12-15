#!/usr/bin/env bash
# Собирает THIRD_PARTY_LICENSES из лицензий завендоренных Go-модулей
# и npm-пакетов, которые попадают в бандл фронтенда.
# Запуск из корня репозитория: ./build/tools/gen_third_party_licenses.sh
set -euo pipefail

out="THIRD_PARTY_LICENSES"
npm_pkgs=(svelte pdfjs-dist)

emit() { # name version file...
  local name=$1 version=$2; shift 2
  printf '%s\n' "================================================================================"
  printf '%s %s\n' "$name" "$version"
  printf '%s\n\n' "================================================================================"
  local f
  for f in "$@"; do cat "$f"; printf '\n'; done
}

{
  cat <<'HDR'
Лицензии сторонних компонентов / Third-party licenses

Программа «Деперсонализация ПД (152-ФЗ)» распространяется по лицензии MIT
(см. LICENSE) и включает перечисленные ниже сторонние компоненты.

Библиотека github.com/TsubasaBE/go-xlsb распространяется по лицензии
LGPL-3.0-or-later. Её исходный код и исходный код всей программы открыты:
https://github.com/Hidden-Den/depersonalization-service (каталог vendor/),
поэтому программу можно пересобрать с изменённой версией библиотеки.

Файл сгенерирован скриптом build/tools/gen_third_party_licenses.sh.

HDR
  while read -r hash mod ver _; do
    [[ $hash == "#" && $mod != "=>" ]] || continue
    dir="vendor/$mod"
    [[ -d $dir ]] || continue
    files=()
    while IFS= read -r f; do files+=("$f"); done < <(
      find "$dir" -maxdepth 1 -type f \( -iname 'LICENSE*' -o -iname 'LICENCE*' -o -iname 'COPYING*' -o -iname 'NOTICE*' \) | sort)
    if ((${#files[@]} == 0)); then
      echo "нет файла лицензии для $mod" >&2; exit 1
    fi
    emit "$mod" "$ver" "${files[@]}"
  done < vendor/modules.txt

  for pkg in "${npm_pkgs[@]}"; do
    dir="frontend/node_modules/$pkg"
    ver=$(sed -n 's/^  "version": "\(.*\)",$/\1/p' "$dir/package.json")
    files=()
    while IFS= read -r f; do files+=("$f"); done < <(
      find "$dir" -maxdepth 1 -type f \( -iname 'LICENSE*' -o -iname 'NOTICE*' \) | sort)
    emit "npm:$pkg" "v$ver" "${files[@]}"
  done
} > "$out"
echo "записан $out"
