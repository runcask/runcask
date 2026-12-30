#!/bin/bash
# Install only user-local runtime dependencies, without changing the system JDK.
set -euo pipefail
umask 077
requested="${1:-}"
case "$requested" in ""|jdk8|jdk21|jdk25|jre8.zip|jre21.zip|jre25.zip) ;; *) exit 2 ;; esac
default_dir="$HOME/Library/Application Support/Runcask/runtimes"
if [ ! -d "$default_dir" ] && [ -d "$HOME/Library/Application Support/Project2App/runtimes" ]; then
  default_dir="$HOME/Library/Application Support/Project2App/runtimes"
fi
dir="${P2A_RUNTIMES:-$default_dir}"
mkdir -p "$dir"
tmp=$(mktemp -d "$dir/.fetch.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
backup_existing() {
  local target="$1"
  local stamp backup n=0
  stamp=$(date +%Y%m%d-%H%M%S)
  backup="${target}.corrupt-${stamp}-$$"
  while [ -e "$backup" ] || [ -L "$backup" ]; do
    n=$((n + 1))
    backup="${target}.corrupt-${stamp}-$$-${n}"
  done
  mv -n "$target" "$backup"
  test ! -e "$target" && test ! -L "$target"
  echo "已备份异常文件到 $backup"
}
fetch() {
  local file="$1" sha="$2" name="$3"
  if [ -n "$requested" ] && [ "$name" != "$requested" ]; then return; fi
  local target="$dir/$name"
  local had_corrupt=0
  if [ -e "$target" ] || [ -L "$target" ]; then
    if [ -d "$target" ] && [ ! -L "$target" ] && [ -x "$target/bin/javac" ] && [ -f "$target/.distribution-sha256" ] && [ "$(cat "$target/.distribution-sha256")" = "$sha" ]; then return; fi
    if [ -f "$target" ] && [ ! -L "$target" ] && [ "$(shasum -a 256 "$target" | cut -d' ' -f1)" = "$sha" ]; then return; fi
    if [ "${P2A_BACKUP_CORRUPT:-0}" != "1" ]; then
      echo "已有不同版本，请保留并检查 $target" >&2
      return 1
    fi
    had_corrupt=1
  fi
  echo "准备 $name"
  curl -fsSL --proto '=https' --proto-redir '=https' --retry 3 --max-time 300 "https://cdn.azul.com/zulu/bin/$file" -o "$tmp/$file"
  test "$(shasum -a 256 "$tmp/$file" | cut -d' ' -f1)" = "$sha"
  case "$name" in
    *.zip)
      if [ "$had_corrupt" -eq 1 ]; then backup_existing "$target"; fi
      ln "$tmp/$file" "$target" ;;
    *) mkdir "$tmp/$name"
       tar -xzf "$tmp/$file" -C "$tmp/$name"
       javac=$(find "$tmp/$name" -type f -path '*/Contents/Home/bin/javac' -print -quit)
       test -x "$javac"
       home=$(dirname "$(dirname "$javac")")
       echo "$sha" > "$home/.distribution-sha256"
       "$home/bin/java" -version
       if [ "$had_corrupt" -eq 1 ]; then backup_existing "$target"; fi
       test ! -e "$target"
       mv "$home" "$target" ;;
  esac
}
fetch zulu8.98.0.201-ca-jre8.0.514-win_x64.zip 680069ab8e2f2a69f505314942d4e018f5a32161b96ba0281f473248512cf32d jre8.zip
fetch zulu21.54.201-ca-jre21.0.13.1-win_x64.zip 888995f738298e22c34c3e4bf72230573360e4b63a19455ec76c0bf59235a972 jre21.zip
if [ "$requested" = "jre25.zip" ]; then
  fetch zulu25.38.201-ca-jre25.0.5.1-win_x64.zip 6c2c84c1541ea2db58bf15387454b21911505ede8d02cfcb7afba2de680ae379 jre25.zip
fi
case "$(uname -sm)" in
 "Darwin arm64")
  if [ "$requested" = "jdk25" ]; then
    fetch zulu25.38.201-ca-jdk25.0.5.1-macosx_aarch64.tar.gz 249d560d50703f71ae7c4f90c872a6e9c691e6207845786d5b18fd28d30b8fa3 jdk25
  fi
  fetch zulu8.98.0.201-ca-jdk8.0.514-macosx_aarch64.tar.gz 792935f732653f5c4fd4cdc68e3ade65cb1fa1fda6b6769fc5dd8098b330b298 jdk8
  fetch zulu21.54.201-ca-jdk21.0.13.1-macosx_aarch64.tar.gz f6422095eb0d21b6d974cb5af85c121728dfe4bbda0108b1420978e793575adc jdk21
 ;;
 "Darwin x86_64")
  fetch zulu8.98.0.201-ca-jdk8.0.514-macosx_x64.tar.gz 49fc194f8ed1c7d1757ede4d7055f32afa4544b613e3b595d38441419002f759 jdk8
  fetch zulu21.54.201-ca-jdk21.0.13.1-macosx_x64.tar.gz 1a70bba2c5c1d47752cfffb4149d426009944dee6beceac1bfd6d5c13f89a82f jdk21
  if [ "$requested" = "jdk25" ]; then
    fetch zulu25.38.201-ca-jdk25.0.5.1-macosx_x64.tar.gz 3f73b7ca70425d79fb9c5c697b92248731a13d43ff96d41bc74a56778e25e846 jdk25
  fi ;;
 *) case "$requested" in jdk*) echo "当前系统不支持自动下载此 JDK" >&2;exit 1;; esac ;;
esac
if [ -n "$requested" ]; then test -e "$dir/$requested"; fi
echo "已准备 $dir"
