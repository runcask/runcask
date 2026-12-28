#!/bin/bash
# Assemble local test artifacts only. Do not add customer data or runtime archives to Git.
set -eu
umask 077
if [ "$#" -ne 2 ]; then echo "usage: stage-windows.sh C2C_BUNDLE DEPENDENCY_DIR" >&2; exit 2; fi
here=$(cd "$(dirname "$0")/.." && pwd)
kit="$here/Windows-C2C"
test -f "$kit/C2C-Check.exe"
test ! -e "$kit/app" && test ! -e "$kit/deps" || { echo 'Existing runtime files protected.' >&2; exit 1; }
"$here/bin/project2app" verify "$1"
tmp=$(mktemp -d "$kit/.staging-XXXXXXXX")
trap 'rm -rf -- "$tmp"' EXIT
mkdir "$tmp/deps"
for f in jre.zip mysql.zip dotnet.zip win-x64-based-readytorun.zip; do
 cp "$2/$f" "$tmp/deps/$f"
done
(cd "$tmp/deps"; shasum -a 256 -c - <<'HASHES'
739d8f2fd286dc2736d55cc8c9260980baefd275ad48cda242335bb0f08e0795  jre.zip
3b950db31c33fb59252568c012bd9ee5fac50811e778ca7c8f1a0dc91686cd6f  mysql.zip
d1259eddbd6dcbceee3ec848373bbd22dffc49961807fea1912e2da29ce61e74  dotnet.zip
4edb21afc42d036b2e7feca27e982377988097428e32d0cdf300c07ca822d42a  win-x64-based-readytorun.zip
HASHES
)
cp -R "$1" "$tmp/app"
"$here/bin/project2app" verify "$tmp/app"
mv "$tmp/deps" "$kit/deps"
mv "$tmp/app" "$kit/app"
