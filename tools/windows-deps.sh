#!/bin/bash
# Download pinned Windows x64 offline runtime archives into Windows-C2C/deps (or P2A_DEPS).
# Verifies exact SHA-256 digests before linking into place and never overwrites a different file.
set -euo pipefail
umask 077

here=$(cd "$(dirname "$0")/.." && pwd)
dir="${P2A_DEPS:-$here/Windows-C2C/deps}"
mkdir -p "$dir"
stage=$(mktemp -d "$dir/.fetch.XXXXXX")
trap 'rm -rf "$stage"' EXIT

if [ "$#" -eq 0 ]; then
  set -- all
fi

want_all=0
requested=()
for arg in "$@"; do
  case "$arg" in
    all) want_all=1 ;;
    jre.zip|mysql.zip|dotnet.zip|win-x64-based-readytorun.zip) requested+=("$arg") ;;
    *)
      echo "usage: windows-deps.sh [all|jre.zip|mysql.zip|dotnet.zip|win-x64-based-readytorun.zip ...]" >&2
      exit 2
      ;;
  esac
done

wants() {
  local name="$1"
  if [ "$want_all" -eq 1 ]; then return 0; fi
  local item
  for item in "${requested[@]}"; do
    if [ "$item" = "$name" ]; then return 0; fi
  done
  return 1
}

fetch() {
  local name="$1" url="$2" sum="$3"
  if ! wants "$name"; then return 0; fi
  local target="$dir/$name"
  if [ -e "$target" ]; then
    if [ -f "$target" ] && [ ! -L "$target" ] && [ "$(shasum -a 256 "$target" | cut -d' ' -f1)" = "$sum" ]; then
      echo "已就绪 $target"
      return 0
    fi
    echo "已有不同版本，请保留并检查 $target" >&2
    return 1
  fi
  echo "准备 $name"
  if [ -n "${P2A_DOWNLOADS:-}" ] && [ -f "$P2A_DOWNLOADS/$name" ]; then
    cp "$P2A_DOWNLOADS/$name" "$stage/$name"
  elif [ -n "${P2A_DOWNLOADS:-}" ] && [ -f "$P2A_DOWNLOADS/${url##*/}" ]; then
    cp "$P2A_DOWNLOADS/${url##*/}" "$stage/$name"
  else
    curl -fsSL --retry 3 --proto '=https' --proto-redir '=https' --max-time 600 "$url" -o "$stage/$name"
  fi
  test "$(shasum -a 256 "$stage/$name" | cut -d' ' -f1)" = "$sum" || { echo "校验失败，未写入 $target" >&2; return 1; }
  ln "$stage/$name" "$target"
  echo "已就绪 $target"
}

fetch jre.zip "https://github.com/adoptium/temurin17-binaries/releases/download/jdk-17.0.21.1%2B2/OpenJDK17U-jre_x64_windows_hotspot_17.0.21.1_2.zip" 739d8f2fd286dc2736d55cc8c9260980baefd275ad48cda242335bb0f08e0795
fetch mysql.zip "https://cdn.mysql.com/Downloads/MySQL-8.4/mysql-8.4.10-winx64.zip" 3b950db31c33fb59252568c012bd9ee5fac50811e778ca7c8f1a0dc91686cd6f
fetch dotnet.zip "https://builds.dotnet.microsoft.com/dotnet/Runtime/10.0.16/dotnet-runtime-10.0.16-win-x64.zip" d1259eddbd6dcbceee3ec848373bbd22dffc49961807fea1912e2da29ce61e74
fetch win-x64-based-readytorun.zip "https://github.com/microsoft/garnet/releases/download/v2.2.15/win-x64-based-readytorun.zip" 4edb21afc42d036b2e7feca27e982377988097428e32d0cdf300c07ca822d42a
