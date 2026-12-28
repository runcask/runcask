#!/bin/zsh
# Launch Project2App local workbench in the browser.
set -eu
umask 077
here=${0:A:h}
export PATH="/opt/homebrew/bin:/usr/local/bin:$PATH"
cd "$here"
print '正在打开 Project2App。使用完毕后，在网页点击停止服务，再退出工作台。'
exec "$here/bin/studio"
