// Node 22+ client. Only exercise disposable apps started by the integration test.
import assert from 'node:assert/strict'
const [name,base,round] = process.argv.slice(2)
assert.match(base,/^http:\/\/127\.0\.0\.1:\d+$/)
async function call(path, options={}, status=200) {
 const r=await fetch(base+path,{...options,redirect:"manual",signal:AbortSignal.timeout(9000)})
 assert.ok([status].flat().includes(r.status),path+" returned "+r.status)
 return r
}
async function text(path,options) { return (await call(path,options)).text() }
async function json(path,options) { return (await call(path,options)).json() }
function body(method,data) { return {method,headers:{"Content-Type":"application/json"},body:JSON.stringify(data)} }
switch(name) {
 case "http8":assert.ok((await text("/")).includes("HTTP | Java 1.8"));break
 case "micronaut17":assert.ok((await text("/")).includes("Micronaut | Java 17"));break
 case "Rest":
  assert.equal((await json("/greeting?name=Studio")).content,"Hello, Studio!")
  break
 case "MVC":
  assert.match(await text("/greeting?name=Studio"),/Hello, Studio!/)
  break
 case "Forms":{
  const form=age=>({method:"POST",body:new URLSearchParams({name:"Studio",age})})
  assert.match(await text("/",form("15")),/18/)
  const r=await call("/",form("25"),302)
  assert.equal(new URL(r.headers.get('location'),base).pathname,"/results")
  assert.match(await text("/results"),/Congratulations/)
  break
 }
 case "Data":{
  const people=async()=>(await json("/people"))._embedded.people
  if(round==="0"){
   assert.equal((await people()).length,0)
   await call("/people",body("POST",{firstName:"Lin",lastName:"Test"}),201)
   const list=await people()
   assert.equal(list.length,1)
   const path=new URL(list[0]._links.self.href).pathname
   await call(path,body("PATCH",{firstName:"Ming"}),[200,204])
   assert.equal((await json(path)).firstName,"Ming")
  }else{
   const list=await people()
   assert.equal(list.length,1)
   assert.equal(list[0].firstName,"Ming")
   await call(new URL(list[0]._links.self.href).pathname,{method:"DELETE"},[200,204])
   assert.equal((await people()).length,0)
  }
  break
 }
 case "Uploads":{
  const data=new FormData()
  data.set("file",new Blob(["test upload"]),"check.txt")
  await call("/",{method:"POST",body:data},302)
  assert.equal(await text("/files/check.txt"),"test upload")
  break
 }
 case "Actuator":
  assert.equal((await json("/actuator/health")).status,"UP")
  break
 case "WebSocket":
  await new Promise((ok,fail)=>{
   const ws=new WebSocket(base.replace("http:","ws:")+"/gs-guide-websocket",["v12.stomp"])
   const timer=setTimeout(()=>{ws.close();fail(Error("no STOMP response"))},7500)
   ws.onopen=()=>ws.send("CONNECT\naccept-version:1.2\nhost:localhost\n\n\0")
   ws.onerror=()=>fail(Error("WebSocket failed"))
   ws.onmessage=e=>{
    if(e.data.startsWith("CONNECTED")){
     ws.send("SUBSCRIBE\nid:sub1\ndestination:/topic/greetings\n\n\0")
     setTimeout(()=>ws.send('SEND\ndestination:/app/hello\ncontent-type:application/json\n\n{"name":"Studio"}\0'),250)
    }else if(e.data.includes("Hello, Studio!")){clearTimeout(timer);ws.close();ok()}
   }
  })
  break
 case "Fruits":{
  assert.ok((await json("/fruits")).some(f=>f.name==="Apple"))
  const fruit={name:"Pear",description:"Spring"}
  assert.ok((await json("/fruits",body("POST",fruit))).some(f=>f.name==="Pear"))
  assert.ok(!(await json("/fruits",body("DELETE",fruit))).some(f=>f.name==="Pear"))
  break
 }
 case "Qute":assert.match(await text("/items"),/List of Items/);break
 case "Async":assert.match(await text("/hello/greeting/Studio"),/hello Studio/i);break
 default:throw Error("unknown test")
}
