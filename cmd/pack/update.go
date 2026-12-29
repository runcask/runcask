package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runcask/internal/update"
)

func publisher(action string, args []string) error {
	fs := flag.NewFlagSet(action, flag.ContinueOnError)
	key := fs.String("key", "", "项目目录之外的私钥文件路径")
	out := fs.String("out", "", "要创建或更新的清单文件")
	file := fs.String("file", "", "与清单同目录的 EXE 或 Mac ZIP")
	legacy := fs.Bool("legacy-signature", false, "仅用于旧版 Project2App 格式过渡包，使用旧签名格式")
	if e := fs.Parse(args); e != nil {
		return e
	}
	if !filepath.IsAbs(*key) {
		return errors.New("请用 -key 指定项目外的绝对路径")
	}
	root, e := os.Getwd()
	if e != nil {
		return e
	}
	if rel, e := filepath.Rel(root, *key); e == nil && filepath.IsLocal(rel) {
		return errors.New("请把发布密钥保存在项目外")
	}
	if action == "update-key" {
		pub, e := update.CreatePublisherKey(*key)
		if e != nil {
			return e
		}
		fmt.Println("更新公钥", pub)
		return nil
	}
	if *out == "" || *file == "" {
		return errors.New("请指定更新包和清单路径")
	}
	dst, e := filepath.Abs(*out)
	if e != nil {
		return e
	}
	src, e := filepath.Abs(*file)
	if e != nil {
		return e
	}
	var doc update.Document
	if *legacy {
		doc, _, e = update.PublishFeedLegacy(context.Background(), *key, src, dst, "", "")
	} else {
		doc, _, e = update.PublishFeed(context.Background(), *key, src, dst, "", "")
	}
	if e != nil {
		return e
	}
	fmt.Println("已签署更新清单", doc.Entry.ID, doc.Entry.Version, dst)
	return nil
}
