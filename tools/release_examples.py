"""Explicit sample sources for the portable workbenches. Never bundle a developer's extra files."""
import shutil


EXAMPLE_FILES = (
    "examples/gradle-shop/build.gradle",
    "examples/gradle-shop/seeds/visits.sql",
    "examples/gradle-shop/settings.gradle",
    "examples/gradle-shop/src/main/java/demo/Shop.java",
    "examples/node-http/package.json",
    "examples/node-http/server.js",
    "examples/python-http/requirements.txt",
    "examples/python-http/seeds/visits.sql",
    "examples/python-http/server.py",
    "examples/service-group/portal/build.gradle",
    "examples/service-group/portal/settings.gradle",
    "examples/service-group/portal/src/main/java/demo/Server.java",
    "examples/service-group/prices/build.gradle",
    "examples/service-group/prices/settings.gradle",
    "examples/service-group/prices/src/main/java/demo/Server.java",
    "examples/service-group/runcask.json",
    "examples/service-group/stock/build.gradle",
    "examples/service-group/stock/settings.gradle",
    "examples/service-group/stock/src/main/java/demo/Server.java",
)


def copy_examples(base, root):
    for name in EXAMPLE_FILES:
        source = base / name
        if not source.is_file() or source.resolve() != source:
            raise SystemExit("缺少示例文件或路径含链接 " + name)
        dest = root / name
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(source, dest)
