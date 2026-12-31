import Cocoa
import WebKit
let app = NSApplication.shared
app.setActivationPolicy(.prohibited)
let config=WKWebViewConfiguration()
config.websiteDataStore = .nonPersistent()
let w = WKWebView(frame:NSRect(x:0,y:0,width:1160,height:760),configuration:config)
w.load(URLRequest(url: URL(string:CommandLine.arguments[1])!))
func tick(_ seconds:Double){RunLoop.current.run(until:Date().addingTimeInterval(seconds))}
func tryJS(_ source:String)->(String?,Error?){
 var done=false
 var res:String?=nil
 var err:Error?=nil
 w.evaluateJavaScript(source){v,e in
  err=e
  if e==nil{res=String(describing:v ?? "")}
  done=true
 }
 while !done{tick(0.04)}
 return (res,err)
}
func js(_ source:String)->String{
 let (res,err)=tryJS(source)
 if let e=err{print("WebKit error",e);exit(3)}
 return res!
}
func waitReady(){
 for _ in 0..<250{
  let (res,err)=tryJS("Boolean(document.readyState==='complete' && typeof $==='function' && typeof current!=='undefined' && current && $('templateList') && $('templateList').options.length>=8)")
  if err==nil && res=="1"{return}
  tick(0.1)
 }
 let (toast,_)=tryJS("document.querySelector('#toast')?.innerText || ''")
 print("failed waitReady",toast ?? "");exit(5)
}
func check(_ s:String){
 for _ in 0..<200{if js("Boolean("+s+")")=="1"{return};tick(0.1)}
 print("failed",s,js("document.querySelector('#toast')?.innerText"));exit(5)
}
waitReady()
check("current.Welcome&&$('defaults').hidden")
_ = js(#"edit(true);setFolder('C:\\项目\\校园集市\\');true"#)
check("$('appTitle').value==='校园集市'")
_ = js(#"setFolder('\\\\server\\share\\_Test+Demo.');true"#)
check("$('appTitle').value==='Test Demo'")
_ = js(#"setFolder('/Users/example/releases','My-Demo.war');true"#)
check("$('appTitle').value==='My-Demo'&&$('Jar').value==='My-Demo.war'")
_ = js(#"$('appTitle').value='我的应用';setFolder('/Users/example/src');true"#)
check("$('appTitle').value==='我的应用'&&!$('Jar').value")
check(#"leafName('C:\\sql\\01.sql')==='01.sql'&&suggestedName('a'.repeat(42)).length===32"#)
_ = js("edit();true")
_ = js("document.dispatchEvent(new KeyboardEvent('keydown',{key:'k',metaKey:true}));true")
check("$('jump').open")
_ = js("$('query').value='环境';$('query').dispatchEvent(new Event('input'));$('query').dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',bubbles:true}));true")
check("$('env').classList.contains('active')&&!$('jump').open")
_ = js("tab('home');$('tryExample').click();true")
check("guideStep===1 && adding && $('DB').value==='h2' && $('SQL').value==='seeds/visits.sql'")
_ = js("$('guideExit').click();true")
check("$('confirm').open")
_ = js("$('confirm').close('cancel');true")
check("guideStep===1&&dirty")
for i in 2...5 {
 _ = js("$('guideNext').click();true")
 check("guideStep===\(i)&&!moving&&!current.Busy")
 if i==2{check("$('guideResult').innerText.includes('Java 17')")}
 if i==3{
  _ = js("$('previewSQL').click();true")
  check("!checking&&$('sqlResult').innerText.includes('visits.sql')&&!$('guideNext').disabled")
 }
 for size in [390,790,1160]{
  w.setFrameSize(NSSize(width:size,height:760));tick(0.13)
  check("document.body.scrollWidth<=innerWidth")
 }
}
check("!$('guideNext').disabled")
check("$('guideNext').innerText.includes('EXE') && !$('runtimeHint').hidden && $('runtimeHint').innerText.includes('Java 17')")
_ = js("$('guideNext').click();true")
check("$('confirm').open")
_ = js("$('agree').click();true")
for _ in 0..<260{
 if js("Boolean(active(current).Exports?.length&&!current.Busy || current.Phase==='操作失败')")=="1"{break}
 tick(0.4)
}
print(js("JSON.stringify([current.Message,current.Phase,active(current).Exports?.[0]?.Bytes])"))
check("active(current).Exports?.length===1&&!current.Busy && $('guideNext').innerText==='完成'")
_ = js("$('guideNext').click();tab('home');true")
check("!$('findPackage').hidden && $('pkgName').innerText.endsWith('.exe') && $('pipeline').querySelectorAll('[data-state=done]').length===3 && !$('start').hidden")
check("$('activity').hidden")
_ = js("window.savedLog=$('logs').firstChild;true")
tick(1.15)
check("$('logs').firstChild===savedLog")
_ = js("tab('pack');$('verifyAll').click();true")
check("$('checkSummary').innerText.includes('1 个通过')&&!current.Busy")
_ = js("tab('home');$('start').click();true")
check("!!current.URL&&!$('enter').hidden")
check("$('enter').href===current.URL+'/'")
_ = js("$('stop').click();true")
check("!current.Busy&&!current.URL")
print("PASS wizard, SQL preview, keyboard, responsive layout, verification, Java service, stop")

if CommandLine.arguments.contains("--polyglot") {
 for (tool,label) in [("python","Python 3"),("node","Node.js")] {
  _ = js("tab('home');$('newShortcut').click();true")
  check("guideStep===1&&adding")
  _ = js("setFolder(current.SampleDir.replace(/gradle-shop$/, '\(tool)-http'));$('Health').value='/health';true")
  check("$('appTitle').value==='\(tool)-http'")
  for i in 2...5 {
   _ = js("$('guideNext').click();true")
   check("guideStep===\(i)&&!moving&&!current.Busy")
   if i==2 {check("$('guideResult').innerText.includes('\(label)')")}
   if i==3 {
    if tool=="python" {
     _ = js("$('DB').value='sqlite';$('SQL').value='seeds/visits.sql';$('SQL').dispatchEvent(new Event('input',{bubbles:true}));$('trialSQL').click();true")
     check("$('confirm').open")
     _ = js("$('agree').click();true")
     check("!checking&&!current.Busy&&$('sqlResult').innerText.includes('试导入成功')&&$('sqlResult').innerText.includes('visits')")
    } else {
     _ = js("$('DB').value='none';$('DB').dispatchEvent(new Event('input',{bubbles:true}));true")
    }
   }
   for width in [390,1160] {
    w.setFrameSize(NSSize(width:width,height:760));tick(0.1)
    check("document.body.scrollWidth<=innerWidth")
   }
  }
  check("!$('runtimeHint').hidden&&$('runtimeHint').innerText.includes('\(label)')&&!$('kit').innerText.includes('JDBC')")
  _ = js("$('build').click();true")
  check("$('confirm').open")
  _ = js("$('agree').click();true")
  check("!current.Busy&&!current.NeedsBuild&&!$('exportMacOS').disabled&&current.Runtime?.Adapt?.Tool==='\(tool)'")
  _ = js("$('exportMacOS').click();true")
  check("!current.Busy&&active(current).Exports?.[0]?.Name.endsWith('-macOS.zip')&&$('guideNext').innerText==='完成'")
  _ = js("$('guideNext').click();$('verifyAll').click();true")
  check("!guideStep&&!current.Busy&&$('checkSummary').innerText.includes('1 个通过')")
  _ = js("tab('home');$('start').click();true")
  check("!!current.URL&&$('enter').href===current.URL+'/'")
  _ = js("$('stop').click();true")
  check("!current.Busy&&!current.URL&&current.HasData")
  print("PASS",tool,"wizard, Mac export, verification, start, stop")
 }
}
