import AppKit
@preconcurrency import WebKit
import UniformTypeIdentifiers

// A local window for the existing loopback service. Keep project builds outside WebKit.
final class DropBar: NSView {
    var accept: ((URL) -> Void)?
    func directory(_ sender: NSDraggingInfo) -> URL? {
        let files = sender.draggingPasteboard.readObjects(forClasses: [NSURL.self],
            options: [.urlReadingFileURLsOnly: true]) as? [URL]
        guard let url = files?.first, files?.count == 1,
              (try? url.resourceValues(forKeys: [.isDirectoryKey]))?.isDirectory == true || ["jar","war"].contains(url.pathExtension.lowercased()) else { return nil }
        return url
    }
    override func draggingEntered(_ sender: NSDraggingInfo) -> NSDragOperation {
        guard directory(sender) != nil else { return [] }
        layer?.backgroundColor = NSColor.controlAccentColor.withAlphaComponent(0.2).cgColor
        return .copy
    }
    override func draggingExited(_ sender: NSDraggingInfo?) { layer?.backgroundColor = nil }
    override func performDragOperation(_ sender: NSDraggingInfo) -> Bool {
        draggingExited(nil)
        guard let url = directory(sender) else { return false }
        accept?(url)
        return true
    }
}
final class Desktop: NSObject, NSApplicationDelegate, NSWindowDelegate, WKNavigationDelegate, WKScriptMessageHandler {
    let window = NSWindow(contentRect: NSRect(x: 0,y: 0,width: 1160,height: 795),
        styleMask: [.titled,.closable,.miniaturizable,.resizable], backing: .buffered, defer: false)
    let service = Process()
    let pipe = Pipe()
    var status: NSStatusItem!
    var web: WKWebView!
    var endpoint: URL?
    var leaving = false
    var closing = false
    var configured = false
    var launchedAt: Date?
    let base = Bundle.main.bundleURL.deletingLastPathComponent()

    func applicationDidFinishLaunching(_ note: Notification) {
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        config.userContentController.add(self, name: "studio")
        web = WKWebView(frame: .zero, configuration: config)
        web.navigationDelegate = self
        window.title = "Runcask"
        window.delegate = self
        window.minSize = NSSize(width: 790,height: 580)
        window.isReleasedWhenClosed = false
        window.center()
        let content = window.contentView!
        let bar = DropBar()
        bar.wantsLayer = true
        bar.registerForDraggedTypes([.fileURL])
        bar.accept = { [weak self] url in self?.call("importFolder",url.path) }
        let label = NSTextField(labelWithString: "将项目文件夹、可执行 JAR 或 WAR 拖到此处添加")
        label.toolTip = "关闭窗口后，可从菜单栏重新打开工作台"
        label.font = .systemFont(ofSize: 11.5, weight: .medium)
        label.textColor = .tertiaryLabelColor
        let hairline = NSBox()
        hairline.boxType = .separator
        hairline.translatesAutoresizingMaskIntoConstraints = false
        for view in [bar, web!] { view.translatesAutoresizingMaskIntoConstraints = false; content.addSubview(view) }
        label.translatesAutoresizingMaskIntoConstraints = false
        bar.addSubview(label)
        bar.addSubview(hairline)
        NSLayoutConstraint.activate([
            bar.topAnchor.constraint(equalTo:content.topAnchor),bar.heightAnchor.constraint(equalToConstant:28),
            bar.leadingAnchor.constraint(equalTo:content.leadingAnchor),bar.trailingAnchor.constraint(equalTo:content.trailingAnchor),
            label.centerXAnchor.constraint(equalTo:bar.centerXAnchor),label.centerYAnchor.constraint(equalTo:bar.centerYAnchor),
            hairline.bottomAnchor.constraint(equalTo:bar.bottomAnchor),hairline.leadingAnchor.constraint(equalTo:bar.leadingAnchor),
            hairline.trailingAnchor.constraint(equalTo:bar.trailingAnchor),
            web.topAnchor.constraint(equalTo:bar.bottomAnchor),web.bottomAnchor.constraint(equalTo:content.bottomAnchor),
            web.leadingAnchor.constraint(equalTo:content.leadingAnchor),web.trailingAnchor.constraint(equalTo:content.trailingAnchor)
        ])
        menus()
        show()
        launch()
    }
    func menus() {
        let main = NSMenu()
        let app = NSMenu()
        main.addItem(withTitle:"Runcask",action:nil,keyEquivalent:"").submenu = app
        let edit = NSMenu(title:"编辑")
        main.addItem(withTitle:"编辑",action:nil,keyEquivalent:"").submenu = edit
        for (s,a,k) in [("撤销","undo:","z"),("剪切","cut:","x"),("复制","copy:","c"),("粘贴","paste:","v"),("全选","selectAll:","a")] {
            edit.addItem(withTitle:s,action:NSSelectorFromString(a),keyEquivalent:k)
        }
        status = NSStatusBar.system.statusItem(withLength:NSStatusItem.variableLength)
        status.button?.image = NSImage(systemSymbolName:"square.3.layers.3d", accessibilityDescription:"Runcask")
        if status.button?.image == nil { status.button?.title = "RC" }
        status.button?.toolTip = "Runcask"
        let tray = NSMenu()
        for menu in [app,tray] {
            menu.addItem(withTitle:"打开工作台",action:#selector(show),keyEquivalent:"").target = self
            menu.addItem(withTitle:"添加项目…",action:#selector(pickProject),keyEquivalent:menu===app ? "n" : "").target = self
            menu.addItem(withTitle:"在浏览器中打开",action:#selector(browser),keyEquivalent:"").target = self
            menu.addItem(.separator())
            menu.addItem(withTitle:"退出 Runcask",action:#selector(quit),keyEquivalent:menu===app ? "q" : "").target = self
        }
        app.addItem(withTitle:"关闭窗口",action:#selector(NSWindow.performClose(_:)),keyEquivalent:"w").target = window
        status.menu = tray
        NSApp.mainMenu = main
    }
    @objc func show() {
        NSApp.activate(ignoringOtherApps:true)
        window.makeKeyAndOrderFront(nil)
    }
    @objc func browser() {
        guard configured, !closing else {return}
        let env = ProcessInfo.processInfo.environment
        let data = NSHomeDirectory()+"/Library/Application Support/Runcask"
        let legacy = NSHomeDirectory()+"/Library/Application Support/Project2App"
        let fm = FileManager.default
        let fallbackRoot = fm.fileExists(atPath:data+"/studio") ? data : (fm.fileExists(atPath:legacy+"/C2C/studio") ? legacy+"/C2C" : (fm.fileExists(atPath:legacy+"/studio") ? legacy : data))
        let root = env["RUNCASK_DATA"] ?? env["P2A_DATA"] ?? fallbackRoot
        let path = URL(fileURLWithPath:root).appendingPathComponent("studio/url")
        guard let raw = try? String(contentsOf:path, encoding:.utf8), let url = URL(string:raw),
              url.host=="127.0.0.1",url.scheme=="http",url.port==endpoint?.port else {return}
        NSWorkspace.shared.open(url)
    }
    @objc func pickProject() { pick("importFolder") }
    func pick(_ fn: String) {
        show()
        let panel = NSOpenPanel()
        let icon = fn == "assignIcon"
        let sql = fn == "assignSQL"
        panel.canChooseDirectories = !icon && !sql
        panel.canChooseFiles = true
        if !icon && !sql { panel.allowedContentTypes = ["jar","war"].compactMap { UTType(filenameExtension:$0) } }
        if sql, let kind = UTType(filenameExtension:"sql") { panel.allowedContentTypes = [kind] }
        if icon { panel.allowedContentTypes = [.png] }
        panel.allowsMultipleSelection = sql
        panel.prompt = sql ? "追加脚本" : (icon ? "选择图标" : "选择项目")
        panel.beginSheetModal(for:window) { [weak self] answer in
            if answer == .OK { self?.call(fn,panel.urls.map { $0.path }.joined(separator:"\n")) }
        }
    }
    func call(_ fn:String,_ path:String) {
        var isDir: ObjCBool = false
        let archive = (fn=="assignFolder" || fn=="importFolder") && FileManager.default.fileExists(atPath:path, isDirectory:&isDir) && !isDir.boolValue
        let url = URL(fileURLWithPath:path)
        let values = archive ? [url.deletingLastPathComponent().path,url.lastPathComponent] : [path]
        guard configured, let args = try? JSONSerialization.data(withJSONObject:values),
            let str = String(data:args,encoding:.utf8) else { return }
        web.evaluateJavaScript("window."+fn+"(..."+str+");void 0",completionHandler:nil)
    }
    func launch() {
        let binary = base.appendingPathComponent("bin/studio")
        var env = ProcessInfo.processInfo.environment
        env["PATH"] = [env["PATH"] ?? "/usr/bin:/bin","/opt/homebrew/bin","/usr/local/bin"].joined(separator:":")
        env["P2A_PANEL"] = "native"
        service.environment = env
        service.executableURL = binary
        service.currentDirectoryURL = base
        service.standardOutput = pipe
        service.standardError = FileHandle.nullDevice
        service.terminationHandler = { [weak self] child in
            DispatchQueue.main.async {
                guard let self = self else {return}
                if self.closing { self.closeApp() }
                else if child.terminationStatus == 0 && self.configured, let began = self.launchedAt, Date().timeIntervalSince(began) > 1.0 {
                    self.closeApp()
                }
                else if child.terminationStatus != 0 {
                    self.fail("工作台服务意外结束，请重新打开。")
                }
            }
        }
        launchedAt = Date()
        do { try service.run() } catch {
            fail("未能启动工作台。请将 Runcask.app 放在与 bin 文件夹相同的目录。")
            return
        }
        DispatchQueue.global().async {
            let input = self.pipe.fileHandleForReading
            var first = Data()
            var sent = false
            while true {
                let bytes = input.availableData
                if bytes.isEmpty {break}
                if sent {continue}
                first.append(bytes)
                if let end = first.firstIndex(of:10) {
                    let line = String(decoding:first[..<end], as:UTF8.self)
                    sent = true
                    DispatchQueue.main.async { self.connect(line) }
                } else if first.count>8192 { self.service.interrupt(); break }
            }
            if !sent { DispatchQueue.main.async { if !self.closing && !self.leaving {self.fail("工作台没有返回启动地址。")} } }
        }
    }
    func connect(_ line:String) {
        let fields = line.split(whereSeparator:{$0.isWhitespace})
        guard fields.count >= 3,fields[0]=="Runcask",fields[1]=="Studio",
            let url = URL(string:String(fields[2])),url.host=="127.0.0.1",url.scheme=="http",url.port != nil else {
            fail("工作台未启动。请检查是否已有工作台在运行。");return
        }
        endpoint = url
        web.load(URLRequest(url:url))
    }
    func webView(_ view: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy)->Void) {
        guard let url=action.request.url,url.host=="127.0.0.1",url.scheme=="http",url.port != nil else {
            decisionHandler(.cancel);return
        }
        if url.port == endpoint?.port && action.targetFrame != nil { decisionHandler(.allow);return }
        if action.targetFrame == nil && url.port != endpoint?.port { NSWorkspace.shared.open(url) }
        decisionHandler(.cancel)
    }
    func webView(_ view:WKWebView,didFinish navigation:WKNavigation!) { configured = true }
    func webView(_ view:WKWebView,didFailProvisionalNavigation navigation:WKNavigation!,withError error:Error){
        let nsError = error as NSError
        if nsError.domain == NSURLErrorDomain && nsError.code == NSURLErrorCancelled { return }
        fail("工作台连接失败，请重新打开。")
    }
    func userContentController(_ controller:WKUserContentController,didReceive message:WKScriptMessage) {
        guard message.frameInfo.isMainFrame, message.frameInfo.request.url?.port == endpoint?.port else {return}
        switch message.body as? String {
        case "quit": finish(false)
        case "interrupt": finish(true)
        case "choose": pick("assignFolder")
        case "icon": pick("assignIcon")
        case "sql": pick("assignSQL")
        default: break
        }
    }
    func finish(_ interrupt:Bool) {
        if closing {return}
        closing=true
        guard service.isRunning else {closeApp();return}
        window.title="正在退出工作台，请等待后台任务完成…"
        if interrupt {service.interrupt()}
    }
    func fail(_ msg:String) {
        guard !leaving && !closing else {return}
        let alert = NSAlert();alert.messageText = "Runcask";alert.informativeText = msg
        alert.runModal();finish(true)
    }
    @objc func quit() {
        show()
        guard !closing else {return}
        guard configured else {finish(true);return}
        web.evaluateJavaScript("window.requestQuit();void 0") { [weak self] _,err in
            if err != nil { self?.finish(true) }
        }
    }
    func closeApp(){leaving = true;NSApp.terminate(nil)}
    func applicationShouldTerminate(_ sender:NSApplication)->NSApplication.TerminateReply {
        if leaving { return .terminateNow }
        DispatchQueue.main.async {self.quit()}
        return .terminateCancel
    }
    func applicationShouldHandleReopen(_ sender:NSApplication,hasVisibleWindows flag:Bool)->Bool {show();return true}
    func windowShouldClose(_ sender:NSWindow)->Bool {sender.orderOut(nil);return false}
}
// Only accept the temporary directory created by Studio in this installation.
if CommandLine.arguments.count == 3 && CommandLine.arguments[1] == "--trash-staged-exports" {
    let files = FileManager.default
    let root = Bundle.main.bundleURL.deletingLastPathComponent().appendingPathComponent("local/exports", isDirectory:true)
    let source = URL(fileURLWithPath:CommandLine.arguments[2], isDirectory:true).standardizedFileURL
    guard source.deletingLastPathComponent().resolvingSymlinksInPath().path == root.resolvingSymlinksInPath().path,
          source.lastPathComponent.range(of:"^Runcask-[0-9]+$", options:.regularExpression) != nil,
          let attrs = try? source.resourceValues(forKeys:[.isDirectoryKey,.isSymbolicLinkKey]),
          attrs.isDirectory == true, attrs.isSymbolicLink == false else { exit(2) }
    var destination:NSURL?
    do {
        try files.trashItem(at:source, resultingItemURL:&destination)
        guard let path = destination?.path else { exit(3) }
        FileHandle.standardOutput.write(Data(path.utf8))
        exit(0)
    } catch { exit(1) }
}
let app = NSApplication.shared
let delegate = Desktop()
app.setActivationPolicy(.regular)
app.delegate = delegate
app.run()
