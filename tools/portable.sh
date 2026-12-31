#!/bin/bash
# Download only named packages. Work in a private staging directory, never overwrite a different installation.
set -euo pipefail
umask 077
default_dir="$HOME/Library/Application Support/Runcask/portable"
if [ ! -d "$default_dir" ] && [ -d "$HOME/Library/Application Support/Project2App/portable" ]; then
  default_dir="$HOME/Library/Application Support/Project2App/portable"
fi
dir="${P2A_PORTABLE:-$default_dir}"
mkdir -p "$dir"
stage=$(mktemp -d "$dir/.fetch.XXXXXX")
trap 'rm -rf "$stage"' EXIT
fetch() {
 local path="$1" url="$2" sum="$3"
 if [ -n "${P2A_DOWNLOADS:-}" ] && [ -f "$P2A_DOWNLOADS/${url##*/}" ]; then
   cp "$P2A_DOWNLOADS/${url##*/}" "$path"
 else
 curl -fsSL --retry 3 --proto '=https' --proto-redir '=https' --max-time 540 "$url" -o "$path"
 fi
 test "$(shasum -a 256 "$path" | cut -d' ' -f1)" = "$sum" || { echo '校验失败，保留原文件' >&2; exit 1; }
}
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
 previous="$backup"
 echo "已备份异常运行库到 $backup"
}
publish_prepared() {
 local src="$1" target="$2" repair="$3" previous=""
 if [ "$repair" = 1 ]; then backup_existing "$target"; fi
 if [ ! -e "$target" ] && [ ! -L "$target" ] && mv -n "$src" "$target" && [ ! -e "$src" ]; then return 0; fi
 if [ -n "$previous" ] && [ ! -e "$target" ] && [ ! -L "$target" ]; then
  mv -n "$previous" "$target" || echo "原运行库仍在 $previous" >&2
 fi
 echo "安装失败，请检查 $target" >&2
 return 1
}
can_repair() {
 if [ "${P2A_BACKUP_CORRUPT:-0}" != 1 ]; then
  echo "已有异常目录，请检查 $1。备份后重新安装可设置 P2A_BACKUP_CORRUPT=1" >&2
  return 1
 fi
}
check_pg() {
 local root="$1" name
 [ -d "$root" ] && [ ! -L "$root" ] && [ -f "$root/.verified" ] && [ ! -L "$root/.verified" ] || return 1
 [ "$(cat "$root/.verified")" = "$digest" ] && [ -s "$root/share/postgresql/postgres.bki" ] || return 1
 for name in postgres initdb pg_ctl; do
  [ -f "$root/bin/$name" ] && [ ! -L "$root/bin/$name" ] && [ -x "$root/bin/$name" ] && [ -s "$root/bin/$name" ] || return 1
 done
 "$root/bin/postgres" --version >/dev/null
}
check_gradle() {
 local root="$1"
 [ -d "$root" ] && [ ! -L "$root" ] && [ -f "$root/.verified" ] && [ ! -L "$root/.verified" ] &&
 [ "$(cat "$root/.verified")" = "$sha" ] && [ -s "$root/lib/gradle-launcher-${name#gradle-}.jar" ] &&
 [ -f "$root/bin/gradle" ] && [ ! -L "$root/bin/gradle" ] && [ -x "$root/bin/gradle" ] && [ -s "$root/bin/gradle" ]
}
jar() {
 local file="${1##*/}.jar" sum="$2" had_corrupt=0
 if [ -e "$dir/$file" ] || [ -L "$dir/$file" ]; then
   if [ -f "$dir/$file" ] && [ ! -L "$dir/$file" ] && [ "$(shasum -a 256 "$dir/$file" | cut -d' ' -f1)" = "$sum" ]; then return; fi
   if [ "${P2A_BACKUP_CORRUPT:-0}" != "1" ]; then exit 1; fi
   had_corrupt=1
 fi
 fetch "$stage/$file" "https://repo.maven.apache.org/maven2/$1.jar" "$sum"
 publish_prepared "$stage/$file" "$dir/$file" "$had_corrupt"
}
case "${1:-}" in
 postgresql)
 jar org/postgresql/postgresql/42.7.15/postgresql-42.7.15 9776fca62dfc84f312d5c1aff9791f6f3cf56d518a8eca4a3a8dca7a95ef8881
 base=https://repo.maven.apache.org/maven2/io/zonky/test/postgres
 arm_digest=31fcf0b329fa909e050c1bc615bdb0fd6180add1043c2612f5acd5a086449c0b
 intel_digest=aa639f96ffc1358a6191364835d93a8739289cee01d95ff1eab54ffe365625a8
 win=embedded-postgres-binaries-windows-amd64
 case "$(uname -m)" in
  arm64) mac=embedded-postgres-binaries-darwin-arm64v8;digest="$arm_digest" ;;
  x86_64) mac=embedded-postgres-binaries-darwin-amd64;digest="$intel_digest" ;;
  *) echo "此 Mac 架构暂不支持自动安装 PostgreSQL" >&2;exit 1 ;;
 esac
 if ! check_pg "$dir/pg17"; then
  repair=0
  if [ -e "$dir/pg17" ] || [ -L "$dir/pg17" ]; then can_repair "$dir/pg17"; repair=1; fi
  fetch "$stage/mac.jar" "$base/$mac/17.12.0/$mac-17.12.0.jar" "$digest"
  mkdir "$stage/pg17"
  /usr/bin/unzip -p "$stage/mac.jar" '*.txz' | /usr/bin/tar -xJf - -C "$stage/pg17"
  echo "$digest" > "$stage/pg17/.verified"
  check_pg "$stage/pg17"
  publish_prepared "$stage/pg17" "$dir/pg17" "$repair"
 fi
 archive=pg17-windows.txz
 win_jar_sha=bebadbe868ed53adb1c12033a381e41005915205ea9fedaa2349f5467fa7016b
 win_txz_sha=2456fe3f7b6a43a265b9b7220c575d2e4ef862720025d3990214e4bd02c3e1d1
 need_win_pg=0
 had_corrupt_pg=0
 if [ ! -e "$dir/$archive" ] && [ ! -L "$dir/$archive" ]; then
  need_win_pg=1
 elif [ ! -f "$dir/$archive" ] || [ -L "$dir/$archive" ] || [ "$(shasum -a 256 "$dir/$archive" | cut -d' ' -f1)" != "$win_txz_sha" ]; then
  if [ "${P2A_BACKUP_CORRUPT:-0}" = "1" ]; then
   need_win_pg=1
   had_corrupt_pg=1
  else
   exit 1
  fi
 fi
 if [ "$need_win_pg" -eq 1 ]; then
  fetch "$stage/win.jar" "$base/$win/17.12.0/$win-17.12.0.jar" "$win_jar_sha"
  /usr/bin/unzip -p "$stage/win.jar" '*.txz' > "$stage/$archive"
  test "$(shasum -a 256 "$stage/$archive" | cut -d' ' -f1)" = "$win_txz_sha"
  publish_prepared "$stage/$archive" "$dir/$archive" "$had_corrupt_pg"
 fi
 test "$(shasum -a 256 "$dir/$archive" | cut -d' ' -f1)" = "$win_txz_sha" ;;
 gradle|gradle9)
 name=gradle-8.14.3
 sha=bd71102213493060956ec229d946beee57158dbd89d0e62b91bca0fa2c5f3531
 if [ "$1" = gradle9 ]; then
   name=gradle-9.2.1
   sha=72f44c9f8ebcb1af43838f45ee5c4aa9c5444898b3468ab3f4af7b6076c5bc3f
 fi
 if check_gradle "$dir/$name"; then exit 0; fi
 repair=0
 if [ -e "$dir/$name" ] || [ -L "$dir/$name" ]; then can_repair "$dir/$name"; repair=1; fi
 fetch "$stage/gradle.zip" "https://downloads.gradle.org/distributions/$name-bin.zip" "$sha"
 /usr/bin/unzip -q "$stage/gradle.zip" -d "$stage"
 echo "$sha" > "$stage/$name/.verified"
 check_gradle "$stage/$name"
 publish_prepared "$stage/$name" "$dir/$name" "$repair" ;;
 h2) jar com/h2database/h2/2.3.232/h2-2.3.232 8dae62d22db8982c3dcb3826edb9c727c5d302063a67eef7d63d82de401f07d3 ;;
 sqlite)
 jar org/xerial/sqlite-jdbc/3.49.1.0/sqlite-jdbc-3.49.1.0 5c8609d2ca341deb8c6f71778974b5ba4995c7d32d7c7c89d9392a3e72c39291
 jar org/slf4j/slf4j-api/2.0.17/slf4j-api-2.0.17 7b751d952061954d5abfed7181c1f645d336091b679891591d63329c622eb832 ;;
 *) echo '请选择 gradle、gradle9、postgresql、h2 或 sqlite' >&2; exit 2 ;;
esac
