'use strict'
const $=id=>document.getElementById(id)
const text=(id,val)=>$(id).textContent=val??''
const hide=(id,flag)=>$(id).hidden=flag
const make=(tag,label,cls='')=>{const n=document.createElement(tag);n.className=cls;n.textContent=label;return n}
const btn=(label,fn,disabled=false)=>{const b=make('button',label);b.type='button';b.disabled=disabled;b.onclick=fn;return b}
const on=(id,fn)=>$(id).onclick=fn
let current,offline=false,finished=false,adding=false,dirty=false,toastTimer,queue=Promise.resolve(),pending=0,showAllExports=false,showAllRevisions=false
const native=window.webkit?.messageHandlers?.studio
const active=x=>x.Book.Projects?.find(p=>p.ID===x.Book.Active)
function shortName(p){
 if(!p?.Build)return '尚未构建'
 if(p.Build==='demo')return '内置演示版'
 const stamp=/-(\d{4})(\d\d)(\d\d)-(\d\d)(\d\d)(\d\d)-\d+$/.exec(p.Build)
 return stamp?stamp[2]+'-'+stamp[3]+' '+stamp[4]+':'+stamp[5]+':'+stamp[6]:'本机构建'
}
function toast(msg){text('toast',msg);hide('toast',false);clearTimeout(toastTimer);toastTimer=setTimeout(()=>hide('toast',true),2800)}
async function copy(value){
 try{await navigator.clipboard.writeText(value);toast('已复制')}catch{
 const el=make('textarea',value);document.body.append(el);el.select();const ok=document.execCommand('copy');el.remove();toast(ok?'已复制':'请手动选择文字复制')
 }}
function ask(title,why,reset=false){
 const d=$('confirm')
 if(d.open)return Promise.resolve(false)
 text('what',title);text('why',why);d.returnValue='';hide('confirmText',!reset);$('confirmText').value=''
 $('agree').disabled=reset;$('confirmText').oninput=()=>$('agree').disabled=$('confirmText').value!=='RESET'
 return new Promise(done=>{d.onclose=()=>done(d.returnValue==='ok'&&(!reset||$('confirmText').value==='RESET'));d.showModal()})
}
document.querySelectorAll('[data-icon]').forEach(b=>b.insertAdjacentHTML('afterbegin','<svg class="icon" viewBox="0 0 24 24"><path d="'+b.dataset.icon+'"/></svg>'))
function tab(id){
 if(guideStep)closeGuide()
 document.querySelectorAll('article').forEach(a=>a.classList.toggle('active',a.id===id))
 document.querySelectorAll('[data-tab]').forEach(b=>{b.classList.toggle('on',b.dataset.tab===id);if(b.dataset.tab===id){text('title',b.textContent.split(' · ')[0]);b.setAttribute('aria-current','page')}else b.removeAttribute('aria-current')})
 window.scrollTo(0,0)
}
document.querySelectorAll('[data-tab],[data-go]').forEach(b=>b.onclick=()=>tab(b.dataset.tab||b.dataset.go))
const choiceKeys='Backend Module Frontend Jar DB Database SQL Cache API Entry Prefix JVM Framework Heap Health Routes WebDir DDL UILabels'.split(' ')
const engine=x=>x?.Adapt?.Framework||(x?.SpringBoot?'spring':'http')
const engineLabel=x=>({spring:'Spring Boot',quarkus:'Quarkus',micronaut:'Micronaut',http:'Java HTTP',fastapi:'FastAPI',flask:'Flask',django:'Django',python:'Python HTTP',express:'Express',nestjs:'NestJS',nextjs:'Next.js',fastify:'Fastify',node:'Node.js HTTP'})[engine(x)]||engine(x)
const runtime=x=>x?.Adapt?.Tool==='python'?'Python 3':x?.Adapt?.Tool==='node'?'Node.js':'Java '+(x?.Adapt?.Runtime||17)
function recipientHint(kit,full,mac,platform){
 if(!kit)return ''
 const notes=[],tool=kit.Adapt?.Tool
 if(tool==='python'||tool==='node'){
 const native=kit.Findings?.find(f=>f.Code==='NATIVE_MODULES')
 notes.push('接收电脑需安装 '+runtime(kit)+'。'+(native?.Message||'含原生依赖时，请在与接收电脑相同的系统和架构上构建。'))
 if(tool==='node'&&kit.DBKind==='sqlite'&&kit.Scripts?.length)notes.push('导入 SQLite 需使用支持 node:sqlite 的 Node.js，或另装 Python 3、sqlite3。')
 }else if(mac)notes.push(full?(platform==='darwin'?'Mac 包将内嵌当前架构的 Java 运行库。':'跨平台内嵌 Java 请用 pack -mac-jre 指定 Mac 运行库。'):'Mac 接收电脑需安装 '+runtime(kit)+'。如需内嵌，请在 Mac 上勾选完整运行库。')
 if(mac){
 const services=[]
 if(kit.DBKind==='postgresql')services.push('Runcask 的 PostgreSQL 17 组件')
 if(kit.Database&&!kit.DBKind)services.push('MySQL 8.4')
 if(kit.Redis)services.push('Redis')
 if(services.length)notes.push('Mac 接收电脑还需准备 '+services.join('、')+'。')
 }
 return notes.join(' ')
}
function steps(scan,online,central){
 const a=scan.Adapt
 const list=[]
 if(central&&(!a||a.Tool==='maven'))list.push('使用独立的 Maven Central 配置')
 if(!a||a.WebScript&&a.WebScript!=='static'){const mgr=a?.WebManager||'npm';list.push(mgr==='npm'?'npm ci '+(online?'--prefer-offline':'--offline'):mgr+' install · 锁定版本',mgr+' run '+(a?.WebScript||'build:prod'))}
 if(a?.WebScript==='static')list.push('复制静态页面 '+a.Frontend)
 if(a?.Tool==='python'){
 list.push('复制 Python 应用 '+(a.Backend||'.')+' · 入口 '+(a.StartFile||'main.py'))
 list.push('如含 requirements.txt，将依赖安装至 python-deps'+(online?'':'（离线模式）'))
 }else if(a?.Tool==='node'){
 if(a.NodeManager)list.push(a.NodeManager+' install'+(online?'':' --offline'))
 if(a.NodeBuild)list.push((a.NodeManager||'npm')+' run '+a.NodeBuild)
 list.push('收集 Node.js 应用 · 入口 '+(a.StartFile||'server.js'))
 }else if(a?.Tool==='jar')list.push('检查并复制 '+a.Jar)
 else if(a?.Tool==='gradle'){
 const task=({spring:a.BootWar?'bootWar':'bootJar',quarkus:'quarkusBuild',micronaut:'shadowJar'})[engine(scan)]||'build'
 const wrapperCmd=/Win/i.test(navigator.platform||navigator.userAgent||'')?'gradlew.bat':'sh gradlew'
 list.push((a.Wrapper&&online?wrapperCmd:'gradle')+' '+(engine(scan)==='quarkus'?'-Dquarkus.package.jar.type=uber-jar ':'')+(a.Module?':'+a.Module.replaceAll('/',':')+':':'')+task+' --no-daemon -x test'+(online?'':' --offline'))
 }
 else{
 const mod=a?a.Module:scan.Module
 list.push('mvn -B -ntp '+(a?'-DskipTests ':'')+(engine(scan)==='quarkus'?'-Dquarkus.package.jar.type=uber-jar ':'')+(mod?'-pl '+mod+' -am ':'')+'package'+(online?'':' -o'))
 }
 for(const s of scan.Services||[])list.push('构建服务 '+s.Name+' · '+s.Dir+' · '+s.Tool)
 return list.join('\n')
}
const dbLabel=x=>({postgresql:'PostgreSQL 17',h2:'H2',sqlite:'SQLite'})[x?.DBKind]||'MySQL 8.4'
function describe(scan){
 const a=scan.Adapt
 const plan=[(a?.Tool||'maven').toUpperCase(),a?.Jar||a?.StartFile||[a?.Backend||'backend',scan.Module].filter(v=>v&&v!=='.').join('/')||'根目录',runtime(scan)]
 plan.push(engineLabel(scan)+(engine(scan)==='spring'&&scan.SpringBoot?' '+scan.SpringBoot:''))
 const web=a&&!a.Frontend?'后端直接提供页面或接口':(a?.Frontend||'frontend')+' · '+(a?.WebScript||'build:prod')+' · '+scan.API+(a&&!a.Strip?' 保留前缀':' 去掉前缀')
 const services=(scan.Services||[]).map(s=>'服务 '+s.Name+'  ·  '+s.Tool+'  ·  '+(s.Route||'内部访问')+'  ·  健康检查 '+s.Health+(s.DependsOn?.length?'  ·  依赖 '+s.DependsOn.join('、'):''))
 return [plan.join(' · '),...services,'首页 '+(a?.Entry||'/login')+'　'+web,scan.Database?dbLabel(scan)+' · '+scan.Database+'　'+(scan.Scripts?.join(' → ')||'首次创建空库'):'无需数据库'].join('\n')
}
const builtins=[
 ['Spring Boot · MySQL + Redis',{Framework:'spring',DB:'mysql',Cache:'on'}],
 ['Java HTTP · SQLite',{Framework:'http',DB:'sqlite',Cache:'off'}],
 ['Spring Boot · PostgreSQL',{Framework:'spring',DB:'postgresql',Cache:'off'}],
 ['Gradle 计数器 · PostgreSQL',{Framework:'http',DB:'postgresql',SQL:'seeds/visits.sql',Cache:'off'}],
 ['Gradle 计数器 · H2',{Framework:'http',DB:'h2',SQL:'seeds/visits.sql',Cache:'off'}],
 ['Java HTTP · 无数据库',{Framework:'http',DB:'none',Cache:'off'}],
 ['Micronaut · Java 17',{JVM:'17',Framework:'micronaut'}],
 ['Quarkus · Java 21',{JVM:'21',Framework:'quarkus'}],
 ['Python · FastAPI + SQLite',{Framework:'fastapi',DB:'sqlite',Cache:'off'}],
 ['Python · HTTP + SQLite',{Framework:'python',DB:'sqlite',Cache:'off'}],
 ['Node.js · Express + SQLite',{Framework:'express',DB:'sqlite',Cache:'off'}],
 ['Node.js · HTTP 无数据库',{Framework:'node',DB:'none',Cache:'off'}]
].map(([Name,Choices])=>({Name,Choices,builtin:true}))
const patterns=()=>[...builtins,...(current.Book.Templates||[])]
const chosenTemplate=()=>patterns()[Number($('templateList').value)]
function templatePreview(){
 const t=chosenTemplate();if(!t)return
 const c=t.Choices
 const pyFws=['fastapi','flask','django','python'],nodeFws=['express','nestjs','nextjs','fastify','node']
 const rtText=pyFws.includes(c.Framework)?'Python 3':nodeFws.includes(c.Framework)?'Node.js':c.JVM?'Java '+c.JVM:'自动识别运行环境'
 text('templateInfo',[t.builtin?'内置':'我的模板',c.Framework||'自动识别框架',rtText,c.DB||'自动识别数据库',c.SQL?'SQL · '+c.SQL.split('\n').filter(Boolean).join(' → '):'',t.Full?'完整运行库':'按需精简'].filter(Boolean).join(' · '))
 for(const id of ['updateTemplate','deleteTemplate'])hide(id,!!t.builtin)
}
function renderTemplates(x,old){
 if(!old||!$('templateList').options.length||JSON.stringify(x.Book.Templates)!==JSON.stringify(old.Book.Templates)){
 const list=$('templateList'),selected=list.selectedOptions[0]?.textContent
 list.replaceChildren(...patterns().map((t,i)=>new Option((t.builtin?'内置 · ':'我的 · ')+t.Name,i)))
 const idx=[...list.options].findIndex(o=>o.textContent===selected)
 list.selectedIndex=Math.max(0,idx);templatePreview()
 }
 for(const id of ['useTemplate','saveTemplate','updateTemplate','deleteTemplate','importTemplate'])$(id).disabled=x.Busy
}
$('templateList').onchange=templatePreview
$('templateName').onkeydown=e=>{
 if(e.key==='Enter'&&!e.isComposing){e.preventDefault();$('saveTemplate').click()}
}
on('showTemplate',async()=>{
 const {Name,Choices,Brand,Full,Central}=chosenTemplate()
 const field=$('templateJSON')
 const value=JSON.stringify({Format:'Runcask/template/1',Template:{Name,Choices,Brand,Full,Central}},null,2)
 if(field.value.trim()&&field.value!==value&&!await ask('替换文本框内容？','原有文字会被所选模板的内容替换。'))return
 field.value=value;field.focus()
})
on('copyTemplate',()=>{
 const value=$('templateJSON').value.trim()
 if(!value)return toast('请先生成模板文本')
 copy(value)
})
on('importTemplate',async()=>{
 const TemplateJSON=$('templateJSON').value.trim()
 if(!TemplateJSON)return toast('请先粘贴模板文本')
 if(new Blob([TemplateJSON]).size>32768)return toast('模板超过 32 KiB')
 if(await api('importTemplate','',{TemplateJSON})){
 $('templateList').selectedIndex=patterns().length-1
 templatePreview();toast('已新增模板。核对摘要后可应用到表单')
 }
})
on('useTemplate',async()=>{
 const v=chosenTemplate(),project=current.Book.Active
 if(!v||!await ask('应用「'+v.Name+'」？','将替换表单中的构建、数据库和品牌设置。保存项目后生效。')||current.Book.Active!==project)return
 for(const k of choiceKeys)$(k).value=v.Choices[k]||''
 for(const k of ['Publisher','Splash','Welcome','Accent'])$(k.toLowerCase()).value=v.Brand?.[k]||(k==='Accent'?'#10695c':'')
 $('full').checked=!!v.Full;$('central').checked=!!v.Central
 $('import').open=!!v.Choices.DB;$('adapter').open=true
 dirty=true;syncQueue();previewBrand();toast('配置已填入，请核对后保存')
})
async function changeTemplate(action){
 const addingTemplate=action==='addTemplate',item=chosenTemplate(),project=current.Book.Active
 const name=addingTemplate?$('templateName').value.trim():item.Name
 if(!name)return toast('请填写模板名称')
 if(!addingTemplate&&(item.builtin||!await ask((action==='deleteTemplate'?'删除':'更新')+'「'+name+'」？','仅影响模板，已保存的项目保持原样。')))return
 if(project!==current.Book.Active)return
 if(await api(action,name,{Source:$('source').value.trim(),Choices:choices(),Brand:branding(),Full:$('full').checked,Central:$('central').checked})){
 $('templateName').value=''
 if(action!=='deleteTemplate')$('templateList').value=String(patterns().findIndex(t=>!t.builtin&&t.Name===name))
 templatePreview();toast(current.Message)
 }
}
on('saveTemplate',()=>changeTemplate('addTemplate'))
on('updateTemplate',()=>changeTemplate('replaceTemplate'))
on('deleteTemplate',()=>changeTemplate('deleteTemplate'))
// Source paths may be Windows or POSIX paths even in the same catalog.
const leafName=path=>path.split(/[\\/]/).filter(Boolean).pop()||''
function suggestedName(path){
 const clean=leafName(path).normalize('NFC').replace(/[^\p{L}\p{N} _().-]+/gu,' ').replace(/^[^\p{L}\p{N}]+/u,'')
 return Array.from(clean).slice(0,32).join('').replace(/[ .]+$/u,'')
}
let autoTitle='',autoJar=''
function suggestTitle(path){
 const field=$('appTitle')
 if(!adding||(field.value&&field.value!==autoTitle))return
 autoTitle=suggestedName(path);field.value=autoTitle
}
function edit(newItem=false,path=''){
 const p=active(current);if(!p)return
 adding=newItem;dirty=false
 $('templates').open=newItem;$('templateName').value=''
 text('formTitle',adding?'添加项目':'项目设置');text('formTag',adding?'独立数据':p.ID)
 text('save',adding?'添加并切换':'保存设置')
 autoTitle=adding?suggestedName(path):'';autoJar=''
 $('appTitle').value=adding?autoTitle:p.Title
 $('version').value=adding?'1.0.0':p.Version
 $('source').value=adding?path:p.Source
 $('icon').value=adding?'':p.Icon||''
 $('online').checked=adding?false:p.Online
 $('full').checked=!adding&&p.Full
 $('central').checked=!adding&&p.Central
 for(const key of choiceKeys)$(key).value=adding?'':p.Choices?.[key]||''
 $('adapter').open=choiceKeys.filter(k=>!['SQL','DB','Database'].includes(k)).some(k=>$(k).value)
 $('import').open=['DB','Database','SQL'].some(k=>$(k).value)
 for(const key of ['Publisher','Splash','Welcome','Accent'])$(key.toLowerCase()).value=(!adding&&p.Brand?.[key])||(key==='Accent'?'#10695c':'')
previewBrand()
syncQueue();hide('formError',true)
}
function pickArchive(jar){
 $('Jar').value=jar;$('Backend').value='';$('Module').value=''
 $('adapter').open=true
 autoJar=jar;suggestTitle(jar.replace(/\.(jar|war)$/i,''));previewBrand()
 dirty=true;syncQueue()
}
function setFolder(path,jar=''){
 $('source').value=path;dirty=true;syncQueue()
 if(jar)pickArchive(jar)
 else {
 if(autoJar&&$('Jar').value===autoJar)$('Jar').value=''
 autoJar='';suggestTitle(path);previewBrand()
 }
}
async function discard(){return !dirty||await ask('放弃未保存的修改？','已保存的项目设置保持不变。')}
window.importFolder=async (path,jar="")=>{
 if(!current||current.Busy||!active(current)||!await discard())return
 tab('projects');edit(true,path);if(jar)pickArchive(jar);dirty=true;$('editBox').scrollIntoView();$('appTitle').focus()
}
function line(box,title,details,...items){
 const row=make('div','','row line'),left=make('div','','grow')
 left.append(make('b',title),make('small',details));row.append(left,...items);$(box).append(row)
}
function events(id,items){$(id).replaceChildren(...items.map(str=>{const d=make('div','','event');d.append(make('time',str.slice(0,8)),make('span',str.slice(10)));return d}))}
async function change(id,action='switch'){
 if(!await discard()){$('select').value=current.Book.Active;return}
 if(action==='archive'&&!await ask('归档此项目？','项目会收起，源码、生成的文件和运行数据都会保留。'))return
 if(await api(action,id)){edit();toast(current.Message)}
 else $('select').value=current.Book.Active
}
function projectLabel(book,item){
 const same=book.Projects.filter(p=>!p.Archived&&p.Title===item.Title)
 if(same.length<2)return item.Title
 const version=item.Title+' · '+item.Version
 return same.filter(p=>p.Version===item.Version).length>1?version+' · '+item.ID.slice(-6):version
}
function library(x,p){
 for(const id of ['select','library','archived','exports'])$(id).replaceChildren()
 let archived=0
 for(const item of x.Book.Projects){
 if(x.Welcome)continue
 const selected=item.ID===p.ID
 if(item.Archived)archived++
 else {
 const label=x.Welcome&&selected?'尚未导入项目':projectLabel(x.Book,item)
 $('select').add(new Option(label,item.ID,selected,selected))
 if(selected)$('select').title=label
 }
 const controls=make('div','','actions')
 if(item.Archived)controls.append(btn('恢复并切换',()=>change(item.ID,'unarchive'),x.Busy))
 else{
 controls.append(selected?make('span','使用中','tag good'):btn('切换',()=>change(item.ID),x.Busy))
 if(x.Book.Projects.filter(p=>!p.Archived).length>1)controls.append(btn('归档',()=>change(item.ID,'archive'),x.Busy))
 }
 line(item.Archived?'archived':'library',item.Title+'   v'+item.Version,item.Source,controls)
 }
 hide('archivedArea',!archived)
 $('verifyAll').disabled=x.Busy||!p.Exports?.length
 const candidates=x.RetireCandidates||[]
 const invalidOrphans=candidates.filter(v=>(v.Kind==='orphan_export'||v.Kind==='orphan_build')&&(v.Checksum==='mismatch'||v.Checksum==='invalid'))
 const unverifiedOrphans=candidates.filter(v=>v.Kind==='orphan_export'&&v.Checksum==='missing')
 const verifiedTargets=candidates.filter(v=>!invalidOrphans.includes(v)&&!unverifiedOrphans.includes(v))
 const sampleNames=(list,limit=12)=>list.length<=limit?list.map(v=>v.Name).join('、'):list.slice(0,limit).map(v=>v.Name).join('、')+' 等共 '+list.length+' 项'
 const noticeParts=[]
 if(x.PublicationError)noticeParts.push(x.PublicationError)
 if(invalidOrphans.length)noticeParts.push('发现 '+invalidOrphans.length+' 个未登记产物校验异常（'+sampleNames(invalidOrphans,6)+'），整理旧版本时将自动跳过，请人工核查。')
 if(unverifiedOrphans.length)noticeParts.push('发现 '+unverifiedOrphans.length+' 个缺少 .sha256 校验文件的未登记安装包（'+sampleNames(unverifiedOrphans,6)+'），整理旧版本时会单独确认。')
 hide('orphanNotice',!noticeParts.length)
 text('orphanNotice',noticeParts.join(' '))
 $('orphanNotice').classList.toggle('err',!!invalidOrphans.length||!!x.PublicationError)
 const actionable=verifiedTargets.length+unverifiedOrphans.length
 hide('retire',!actionable||!x.RetireSnapshot)
 $('retire').disabled=x.Busy
 $('retire').onclick=async()=>{
 const snapStamp=x.CatalogStamp,snapID=x.RetireSnapshot
 const snapVerified=verifiedTargets.slice(),snapUnverified=unverifiedOrphans.slice(),snapInvalid=invalidOrphans.slice()
 let chosen=snapVerified.slice(),includeUnverified=false
 if(snapUnverified.length){
 const unverifiedBytes=snapUnverified.reduce((n,v)=>n+(v.Bytes||0),0)
 const askTitle=snapVerified.length?'一并清理 '+snapUnverified.length+' 个无校验文件的未登记安装包？':'将 '+snapUnverified.length+' 个无校验文件的未登记安装包移到废纸篓？'
 const askBody='以下未登记安装包没有配套 .sha256 校验文件，无法核对原始摘要（共 '+fileSize(unverifiedBytes)+'）。'+(snapVerified.length?'选「取消」则跳过它们，仅整理其余已校验项。':'请确认它们不再需要后再继续。')+'\n'+sampleNames(snapUnverified)
 includeUnverified=await ask(askTitle,askBody)
 if(current.Book.Active!==p.ID)return
 if(includeUnverified)chosen=chosen.concat(snapUnverified)
 if(!chosen.length)return
 }
 const size=chosen.reduce((n,v)=>n+(v.Bytes||0),0)
 const reportCount=chosen.filter(v=>v.Report).length
 const extraParts=[]
 if(reportCount)extraParts.push('含 '+reportCount+' 份配套 HTML 报告')
 if(includeUnverified)extraParts.push('含 '+snapUnverified.length+' 个已单独确认的无校验安装包')
 if(snapInvalid.length)extraParts.push('自动跳过 '+snapInvalid.length+' 个校验异常产物：'+sampleNames(snapInvalid,6))
 const extra=extraParts.length?'（'+extraParts.join('；')+'）':''
 const needFinal=!includeUnverified||snapVerified.length>0||snapInvalid.length>0
 if(!needFinal||await ask('将 '+chosen.length+' 项旧产物移到废纸篓？','保留最近三次构建及导出、当前构建和更新清单引用的安装包'+extra+'。只移动本次确认的产物及配套文件；若执行前目录有新增或变动将自动中止。已缺失的旧产物仅移除清单记录。清空废纸篓后才释放空间。安装包共 '+fileSize(size)+'。\n'+sampleNames(chosen))){
 if(current.Book.Active===p.ID)api('retire',snapStamp,{RetireSnapshot:snapID,RetireUnverified:includeUnverified})
 }
 }
 const results=(p.Exports||[]).map(a=>x.ExportChecks?.[a.Name]).filter(Boolean)
 hide('checkSummary',!results.length)
 text('checkSummary','已检查 '+results.length+' / '+(p.Exports||[]).length+' 个 · '+results.filter(r=>r.Valid).length+' 个通过 · '+results.filter(r=>!r.Valid).length+' 个异常')
 const allExports=p.Exports||[],visibleExports=showAllExports?allExports:allExports.slice(0,10)
 for(const entry of visibleExports){
 const check=x.ExportChecks?.[entry.Name]
 const actions=make('div','','actions')
 if(check)actions.append(make('span',check.When+' · '+check.Label,'tag '+(check.Valid?'good':'bad')))
 actions.append(btn('校验',()=>api('verifyExport',entry.Name),x.Busy),btn('定位文件',()=>api('revealExport',entry.Name),x.Busy),btn('复制 SHA-256',()=>copy(entry.Digest)))
 if(entry.Name.endsWith('.exe'))actions.append(btn('生成更新清单',async()=>{
 if(await ask('为「'+p.Title+'」生成更新清单？',entry.Name+'\n先核对原始导出记录。首次使用将为此项目创建本地私钥，以后沿用。更高版本将替换原清单。仅在本机生成文件，不会上传。')&&current.Book.Active===p.ID)
 api('publishFeed',entry.Name,{ConfirmedDigest:entry.Digest})
 },x.Busy))
 if(check?.MissingSide)actions.append(btn('补回校验文件',async()=>{
 if(await ask('补回 SHA-256 文件？','重新核对 '+entry.Name+' 的大小和内容，仅在校验文件缺失时补写。')&&current.Book.Active===p.ID)api('repairChecksum',entry.Name)
 },x.Busy))
 line('exports',entry.Name,entry.When+' · '+fileSize(entry.Bytes)+(entry.Compressed?' · 压缩节省 '+fileSize(entry.Compressed):'')+(entry.Signed?' · 已签名':' · 未签名'),actions)
 }
 if(allExports.length>10){
 const more=make('div','','actions minor')
 more.append(btn(showAllExports?'收起旧导出记录':'展开其余 '+(allExports.length-10)+' 条导出记录…',()=>{showAllExports=!showAllExports;library(current,active(current))}))
 $('exports').append(more)
 }
 text('revisions',p.Revisions?.length?'':'首次构建成功后会在这里显示记录。')
 const allRevs=p.Revisions||[],visibleRevs=showAllRevisions?allRevs:allRevs.slice(0,10)
 for(const item of visibleRevs){
 const selected=item.Name===p.Build&&!x.NeedsBuild
 const switcher=btn('切换到此版本',async()=>{
 if(!await discard()||!await ask('切换到 '+item.Version+'？','将恢复这次构建的 Java、框架、导入和启动设置。已有应用数据会先备份，源码和数据内容保持原样。'))return
 if(p.ID===current.Book.Active&&await api('selectBuild',item.Name)){edit();toast(current.Message)}
 },x.Busy)
 line('revisions','v'+item.Version+(item.Java?' · Java '+item.Java:'')+' · '+item.Engine,item.When+'　'+item.Name,selected?make('span','当前版本','tag good'):switcher)
 }
 if(allRevs.length>10){
 const more=make('div','','actions minor')
 more.append(btn(showAllRevisions?'收起旧构建历史':'展开其余 '+(allRevs.length-10)+' 条构建历史…',()=>{showAllRevisions=!showAllRevisions;library(current,active(current))}))
 $('revisions').append(more)
 }
 if(!p.Exports?.length)$('exports').append(make('p','暂无导出记录。导出后可在这里校验安装包、定位文件或复制校验值。','note'))
}
function backupTime(id){
 return id.replace(/^(\d{4})(\d{2})(\d{2})-(\d\d)(\d\d)(\d\d)\.(\d{3})\d{6}$/,'$1-$2-$3 $4:$5:$6.$7')
}
function dashboard(x,p){
 const scan=x.Scanned,issues=scan?.Findings?.filter(f=>f.Level==='error')||[]
 const checks=x.Checks||[],missing=checks.filter(c=>!c.OK)
 const stages=$('pipeline').children
 stages[0].dataset.state=!scan?'wait':issues.length?'warn':'done'
 stages[1].dataset.state=!checks.length?'wait':missing.length?'warn':'done'
 stages[2].dataset.state=x.NeedsBuild?(p.Build?'warn':'wait'):'done'
 text('sourceState',!scan?'等待扫描':issues.length?issues.length+' 项需处理':({gradle:'Gradle',jar:'JAR',maven:'Maven',python:'Python',node:'Node.js'})[scan.Adapt?.Tool]||'Maven')
 text('toolsState',checks.length?(checks.length-missing.length)+' / '+checks.length+' 项可用':'尚未检查')
 const item=p.Exports?.[0]
 hide('findPackage',!item)
 text('buildNetwork',p.Online?'允许下载':'仅使用本机缓存')
 $('lastPackage').classList.toggle('empty',!item)
 $('findPackage').disabled=x.Busy
 text('pkgInfo',item?item.When+'　'+fileSize(item.Bytes)+'　'+(item.Signed?'已签名':'未签名'):'')
 text('pkgName',item?item.Name:'此项目还没有导出记录。')
}
on('findPackage',()=>{
 const name=active(current)?.Exports?.[0]?.Name
 if(name&&!current.Busy)api('revealExport',name)
})
function listCommands(){
 const list=$('jumpList'),q=$('query').value.trim().toLowerCase()
 list.replaceChildren()
 function entry(label,group,run){
 if(!label.toLowerCase().includes(q))return
 const b=btn(label,()=>{$('jump').close();run()})
 b.append(make('small',group));list.append(b)
 }
 for(const b of document.querySelectorAll('nav button')){
 if(b.getClientRects().length&&!b.disabled)entry(b.innerText,'页面',()=>b.click())
 }
 if(current&&!current.Busy&&!guideStep&&!current.Welcome){
 for(const p of current.Book.Projects||[])if(!current.Welcome&&!p.Archived)entry(projectLabel(current.Book,p),p.ID===current.Book.Active?'当前项目':'切换项目',()=>p.ID===current.Book.Active?tab('home'):change(p.ID))
 }
 if(!list.children.length)list.append(make('p','没有找到匹配的页面或项目','sub'))
}
$('query').oninput=listCommands
on('closeJump',()=>$('jump').close())
on('openSearch',()=>{
 if(!current||moving||checking||document.querySelector('dialog[open]'))return
 $('query').value='';listCommands();$('jump').showModal();$('query').focus()
})
if(!navigator.platform.includes('Mac'))text('keys','Ctrl K')
document.addEventListener('keydown',e=>{
 if(e.isComposing)return
 if((e.metaKey||e.ctrlKey)&&e.key.toLowerCase()==='k'){
 e.preventDefault();$('openSearch').click()
 }else if($('jump').open){
 const items=[$('query'),...$('jumpList').querySelectorAll('button')],idx=items.indexOf(document.activeElement)
 if(e.key==='ArrowDown'||e.key==='ArrowUp'){
 e.preventDefault();items[(idx+(e.key==='ArrowUp'?-1:1)+items.length)%items.length].focus()
 }else if(e.key==='Enter'&&idx===0){e.preventDefault();items[1]?.click()}
 }
})
function render(x){
 const before=current,p=active(x),maker=x.Mode==='builder',list=x.History||[],failed=x.Phase==='操作失败'||x.Phase==='配置异常'
 current=x
 const changed=before?.Book.Active!==x.Book.Active
 document.body.classList.toggle('maker',maker&&!!p)
 document.title=x.Welcome?'Runcask · 本机工作台':x.Title+' · Runcask'
 const fresh=maker&&x.Welcome&&!!p
 document.body.classList.toggle('welcome',fresh)
 document.body.classList.toggle('installed',!maker)
 text('toolVersion','版本 '+x.StudioVersion)
 text('product',x.Title)
 text('edition',x.Version?'v'+x.Version:'')
 text('sourcePath',x.Source||'')
 hide('firstSteps',!fresh);hide('overview',fresh||maker&&!p);hide('homeFeed',fresh)
 hide('tryExample',!x.SampleDir);hide('homeGuide',!p)
 $('homeGuide').classList.toggle('primary',!!p&&x.NeedsBuild&&!x.Payload)
 for(const key of ['beginProject','tryExample','usePreset','homeGuide','newShortcut'])$(key).disabled=x.Busy

 text('dataTitle',x.Title+' · 本机备份');text('dataPath',x.DataDir)
 text('status',x.Phase);$('status').className='tag '+(x.URL?'good':x.Busy?'warn':failed?'bad':'')
 if(fresh)text('status','未选择项目')
 else text('state',x.URL|| (x.Interrupted&&!x.Busy?'上次数据切换未完成，请打开「数据与备份」':x.Busy?x.Message:maker&&p?.Build&&!x.Payload?'未找到可用的构建文件，请重新检查环境或重新构建':maker&&!x.Payload?'请先构建项目，完成后即可运行':''))
 const rt=x.Runtime||x.Scanned
 text('runtime',runtime(rt));text('framework',engineLabel(rt)+(engine(rt)==='spring'&&rt?.SpringBoot?' '+rt.SpringBoot:''))
 text('cache',rt?.Redis?(x.CacheEngine||(maker?'Redis':'Garnet 2.2')):'未启用')
 text('entryRoute',x.Runtime?x.Entry:rt?.Adapt?.Entry||(rt?.RuoYi?'/login':'—'))
 text('dbName',rt?.Database?dbLabel(rt):'未启用')
 text('db',rt?.Database||'')
 const diag=x.Diagnosis
 hide('catalogRescue',!x.CatalogRecovery)
 hide('replicaWarning',!x.ReplicaFailed)
 if(x.CatalogRecovery){
 const c=x.CatalogRecovery
 text('catalogSummary',c.When+' · '+c.Projects+' 个项目 · '+c.Templates+' 个模板 · 将打开「'+c.Title+'」')
 }
 hide('diagnosis',!diag)
 hide('openDiagLog',!x.HasDiagLog)
 hide('openDiagLog2',!x.HasDiagLog)
 if(diag){
 text('cause',diag.Cause);text('errorCode',diag.Stage+' · '+diag.Code);text('solution',diag.Fix)
 $('retry').disabled=x.Busy
 text('retry',x.Task==='start'?'重新启动':x.Task==='publish'?'重新构建并导出':'重新构建')
 }
 text('notice',failed&&!diag?[x.Message,x.Hint].filter(Boolean).join('  '):'')
 hide('activity',x.Busy?!!x.URL:!failed||!x.Total)
 hide('cancelTask',!x.Busy||!x.CancelID)
 text('cancelTask',x.Task==='start'?'取消启动':x.Task==='trialSQL'?'取消试导入':'取消任务')
 text('stage',x.Phase==='取消中'?x.Message:x.Total?('步骤 '+x.Step+' / '+x.Total+'　'+x.Stage):x.Message)
 text('elapsed',x.Elapsed+' 秒')
 hide('bar',!x.Total);$('bar').max=x.Total||1;$('bar').value=x.Busy||failed?Math.max(x.Step-1,0):x.Step
 for(const id of ['start','quit','scan','build','backup','reset','export','publish','refresh','save','choose','select','add','defaults','report'])$(id).disabled=x.Busy
 hide('start',!!x.URL||maker&&!x.Payload);$('start').disabled=x.Busy||x.Interrupted;hide('enter',!x.URL);$('enter').href=x.URL+(x.Entry||'/login');hide('stop',!x.URL);$('stop').disabled=x.Phase==='停止中'
 if(p){
 renderTemplates(x,before)
 const pub=x.Publication
 hide('publication',!pub)
 text('publishedVersion',pub?'上次生成的本地更新清单 · v'+pub.Version:'')
 text('publishedFiles',pub?pub.File+'   +   '+pub.Feed:'')
 text('publicKey',pub?.Public)
 $('openPublisherKeys').disabled=x.Busy
 if(changed){showAllExports=false;showAllRevisions=false}
 if(changed||(!before&&p))edit()
 if(x.Picked&&before?.Picked!==x.Picked)setFolder(x.Picked)
 if(changed||x.Welcome!==before?.Welcome||JSON.stringify(before?.ExportChecks)!==JSON.stringify(x.ExportChecks)||JSON.stringify(before?.Orphans)!==JSON.stringify(x.Orphans)||before?.RetireSnapshot!==x.RetireSnapshot||before?.PublicationError!==x.PublicationError||JSON.stringify(before?.Publication)!==JSON.stringify(x.Publication)||JSON.stringify(before?.RetireCandidates)!==JSON.stringify(x.RetireCandidates)||before?.Busy!==x.Busy||before?.NeedsBuild!==x.NeedsBuild||JSON.stringify(x.Book)!==JSON.stringify(before?.Book))library(x,p)
 text('activeBuild',p.Build&&!x.Payload?'构建文件缺失或已损坏':shortName(p)+(x.NeedsBuild&&p.Build?' · 导出前需重新构建':''))
 dashboard(x,p)
 text('packName',x.Title+'   v'+x.Version);text('src',x.Source)
 const scan=x.Scanned, findings=scan?.Findings||[],ok=scan&&!findings.some(f=>f.Level==='error')
 text('scanState',ok?(scan.Scripts||[]).length+' 项 SQL':'请处理下方提示')
 text('buildState',p.Online?'允许下载缺失依赖':'离线 · 使用本机缓存')
 const kit=x.NeedsBuild?scan:rt
 const isPoly=kit?.Adapt?.Tool==='python'||kit?.Adapt?.Tool==='node'
 text('kit',!kit||x.NeedsBuild&&!ok?'请先检查识别结果。':(p.Full?'完整运行库':'按需精简')+'　'+[isPoly?runtime(kit)+'（需另装）':runtime(kit),kit.DBKind?dbLabel(kit)+(isPoly?'':kit.DBKind==='postgresql'?' 服务与 JDBC':' JDBC'):'',p.Full?'MySQL 8.4':kit.Database&&!kit.DBKind?'MySQL 8.4 精简版':'',p.Full||kit.Redis?'Garnet + .NET':''].filter(Boolean).join('  +  '))
 const size=x.Estimate
 const mb=n=>(n/1000000).toFixed(1)+' MB'
 text('estimate',!kit||x.NeedsBuild&&!ok||!size?'':size.Missing?.length?'组件缺失或无法读取 · '+size.Missing.join('、'):(size.HasBundle?'压缩前预计约 ':'启动器和运行库约 ')+mb(size.Bytes)+(size.HasBundle?'':'，应用大小待构建')+(size.Saved>0?'　相比完整运行库节省约 '+mb(size.Saved):''))
 const low=size?.Known&&size?.Peak>size?.Free
 const space=n=>n>=1e9?(n/1e9).toFixed(2)+' GB':mb(n)
 text('space',!size?.Known||size.Missing?.length||!kit||x.NeedsBuild&&!ok?'':(size.HasBundle?'导出当前版本 · ':'')+(low?'空间不足 · ':'')+'磁盘可用 '+space(size.Free)+'　打包和试解压预计需 '+space(size.Peak)+(size.HasBundle?'':'，未计入应用和编译缓存'))
 $('space').classList.toggle('err',!!low)
 text('payload','当前版本为 '+shortName(p)+(x.NeedsBuild?'，请先构建。':'。导出当前版本使用已保存的构建。修改源码或 SQL 后请重新构建。'))
 $('export').disabled=x.Busy||x.NeedsBuild||!!size?.Missing?.length||!!low
 const hint=recipientHint(kit,p.Full,x.CanExportMacOS,x.Platform)
 text('runtimeHint',hint);hide('runtimeHint',!hint)
 hide('exportMacOS',!x.CanExportMacOS)
 $('exportMacOS').disabled=x.Busy||x.NeedsBuild
 $('build').disabled=x.Busy||!ok
 $('publish').disabled=x.Busy||!ok||!!(x.NeedsBuild&&(low||size?.Missing?.length))
 hide('report',!p.Build||p.Build==='demo');hide('defaults',!x.HasDemo||p.ID!=='C2C'||p.Build==='demo'&&!x.NeedsBuild)
 $('show').disabled=!x.Last
 if(changed||JSON.stringify(scan)!==JSON.stringify(before?.Scanned)){
 text('details',ok?describe(scan):'')
 for(const f of findings)$('details').append(make('div',f.Code+'　'+f.File+'　'+f.Message,'note'+(f.Level==='error'?' err':'')))
 for(const [field,names] of Object.entries(scan?.Adapt?.Candidates||{})){
 const row=make('div','','actions minor')
 const label={Backend:'后端目录',Frontend:'前端目录',Jar:'启动 JAR',Module:'启动模块',Entry:'打开页面'}[field]
 if(!label)continue
 row.append(make('b','选择'+label))
 for(const name of names)row.append(btn(name,async()=>{
 if(current.Busy||current.Book.Active!==p.ID||moving||checking)return
 if(adding){
 if(!await discard()||current.Book.Active!==p.ID)return
 edit()
 }
 if(guideStep)showStep(2);else tab('projects')
 $('adapter').open=true
 $(field).value=name;dirty=true;syncQueue();$(field).focus()
 toast('已填入'+label+'，保存设置后重新识别')
 }))
 $('details').append(row)
 }
 }
 text('commands',ok?steps(scan,p.Online,p.Central):'请先处理识别提示')
 if(JSON.stringify(x.Checks)!==JSON.stringify(before?.Checks)){
 const checks=x.Checks||[]
 text('count',checks.filter(c=>c.OK).length+' / '+checks.length+' 项路径可用。实际兼容性在运行或打包时检查。')
 $('checks').replaceChildren()
 for(const c of checks)line('checks',c.Group+'　'+c.Label,c.Info,make('span',c.OK?'已找到':c.Corrupt?'异常':'缺失','tag '+(c.OK?'good':'bad')))
 }
 }
 for(const b of ['reset','backup'])$(b).disabled=x.Busy||!x.HasData
 hide('recoverPanel',!x.Interrupted)
 hide('recoverData',!x.RecoveryID)
 $('recoverData').disabled=x.Busy
 if(x.Interrupted)text('recoverNote',x.RecoveryID?'上次重置或恢复意外中断。可校验并找回切换前的原数据，备份时间为 '+backupTime(x.RecoveryID)+'。':'原数据目录异常或存在多份候选文件。为防止误选，已暂停启动和恢复。请打开数据目录核查。')
 if(changed||JSON.stringify(x.Backups)!==JSON.stringify(before?.Backups)||before?.Busy!==x.Busy||before?.Interrupted!==x.Interrupted||before?.BackupCheck?.Checked!==x.BackupCheck?.Checked||before?.Payload!==x.Payload){
 text('copies',x.Backups?.length?'':'暂无备份')
 for(const id of x.Backups||[]){
 const v=x.BackupCheck?.ID===id?x.BackupCheck:null
 const capacity=v?' · 恢复预计需要 '+fileSize(v.RestoreBytes)+(v.Known?'，当时可用 '+fileSize(v.Free)+(v.Free<v.RestoreBytes?'，空间不足':''):''):''
 const detail=v?'上次校验通过 · '+v.Engine+' · '+v.Files+' 个文件 · '+fileSize(v.Bytes)+' · '+v.Checked+capacity:'本机冷备份 · 恢复前将重新校验'
 const disabled=x.Busy||maker&&!x.Payload
 const verify=btn('校验',()=>api('verifyBackup',id),disabled)
 const restore=btn('恢复',async()=>{
 const prompt='恢复到 '+backupTime(id)+'。'+(x.HasData?'当前数据会先备份。':'')+'如果文件损坏或不兼容，恢复将停止。'
 if(await ask('恢复 '+x.Title+'？',prompt)&&current.Book.Active===x.Book.Active&&current.Payload===x.Payload)api('restore',id)
 },disabled||x.Interrupted)
 line('copies',backupTime(id),detail,verify,restore)
 }
 }
 if(!before||JSON.stringify(before.History)!==JSON.stringify(x.History)){
 events('logs',list);events('recent',list.slice(0,4))
 }
 renderUpdates(x,before)
 renderTools(x,p,before)
 if(guideStep)renderGuide(x,p,before)
 if(before?.Busy&&!x.Busy)toast(x.Message)
}
function api(Action='',ID='',extra={}){
 if(finished||(!Action&&pending))return
 const Project=current?.Book.Active||''
 pending++
 queue=queue.then(async()=>{
 try{
 const r=await fetch('api',{method:'POST',headers:{'X-Studio':'__TOKEN__'},body:JSON.stringify({Action,ID,Project,...extra})})
 if(!r.ok)throw Error(await r.text())
 const snapshot=await r.json()
 offline=false
 render(snapshot)
 if(Action==='quit'||Action==='installUpdate'){finished=true;text('status','已退出');text('notice','可以关闭此窗口。');native?.postMessage('quit')}
 return true
 }catch(e){
 const msg=e.message||'工作台已断开，请重新打开'
 if(Action==='save'||Action==='add'){text('formError',msg);hide('formError',false);$('formError').scrollIntoView({block:'center'})}
 else if(Action)toast(msg)
 else {text('notice','工作台连接已断开，请重新打开。');offline=true}
 return false
 }finally{pending--}
 })
 return queue
}
for(const id of ['folder','show','start','stop','backup','report','refresh','scan','choose'])on(id,()=>api(id))
on('export',()=>{if(dirty){tab('projects');toast('请先保存或取消项目设置');return}api('export','',{Sign:$('sign').checked})})
on('exportMacOS',()=>{if(dirty){tab('projects');toast('请先保存或取消项目设置');return}api('exportMacOS')})
window.assignFolder=setFolder
window.assignSQL=paths=>{
 const field=$('SQL')
 field.value=[field.value.trim(),paths].filter(Boolean).join('\n')
 dirty=true;syncQueue();field.focus()
}
if(native){hide('pickSQL',false);on('pickSQL',()=>native.postMessage('sql'))}
window.assignIcon=path=>{$('icon').value=path;dirty=true}
if(native){hide('pickIcon',false);on('pickIcon',()=>native.postMessage('icon'))}
if(native)on('choose',()=>native.postMessage('choose'))
on('cancelTask',async()=>{
 const task=current.CancelID
 if(!task)return
 if(!await ask('取消当前任务？','会停止当前任务并清理临时文件。已完成的构建和安装包仍会保留。'))return
 if(current.CancelID!==task){toast('任务已经结束');return}
 await api('cancelTask',task)
})
on('folder2',()=>api('folder'))
on('recoverData',async()=>{
 const x=current,id=x.RecoveryID
 if(id&&await ask('找回 '+x.Title+' 的原数据？','将核对切换前的备份与原目录，确认一致后把原目录放回。备份会保留。')&&x.Book.Active===current.Book.Active&&id===current.RecoveryID)api('recoverData',id)
})
function renderUpdates(x,before){
 const u=x.Updates
 if(!u)return
 text('updateTitle',u.Name+' · '+u.Current)
 text('updateState',u.Status)
 text('lastUpdate',u.LastResult?'上次安装结果 · '+u.LastResult:'')
 hide('cancelUpdate',!u.Checking||!u.Source.Feed)
 hide('downloadBox',!u.Checking||!u.DownloadSize)
 if(u.Checking&&u.DownloadSize){
 $('updateProgress').max=u.DownloadSize
 $('updateProgress').value=u.Downloaded
 text('downloadDetail',fileSize(u.Downloaded)+' / '+fileSize(u.DownloadSize)+' · '+Math.floor(100*u.Downloaded/u.DownloadSize)+'%')
 }
 hide('updateControls',!u.Available);hide('updateDot',!u.Target)
 if(JSON.stringify(before?.Updates?.Source)!==JSON.stringify(u.Source)){
 $('updateFeed').value=u.Source.Feed;$('updateKey').value=u.Source.Key;$('updateAuto').checked=u.Source.Auto
 }
 $('saveUpdates').disabled=u.Checking
 $('checkUpdates').disabled=u.Checking||!u.Source.Feed
 $('disableUpdates').disabled=!u.Source.Feed
 hide('installUpdate',!u.Target)
 $('installUpdate').disabled=x.Busy||u.Checking
 text('updateReady',u.Target?'待安装 '+u.Target+' · '+fileSize(u.Bytes)+(x.Busy?' · 请先停止应用':''):'')
}
on('copyPublicKey',()=>{if(current.Publication)copy(current.Publication.Public)})
on('openPublisherKeys',()=>api('publisherFolder'))
on('verifyAll',()=>api('verifyAll'))
on('restoreCatalog',async()=>{
 const c=current.CatalogRecovery
 if(c&&await ask('恢复项目清单？','将使用 '+c.When+' 的配置副本。若原文件损坏会另存，数据库、源码和构建文件保持原样。')&&await api('recoverCatalog',c.ID))toast(current.Message)
})
on('saveUpdates',async()=>{
 const UpdateFeed=$('updateFeed').value.trim(),UpdateKey=$('updateKey').value.trim(),AutoUpdate=$('updateAuto').checked
 if(!UpdateFeed||!UpdateKey)return toast('请填写更新清单和公钥')
 if(await ask('确认信任这位发布者？','公钥 '+UpdateKey+'\n清单 '+UpdateFeed+'\n'+(AutoUpdate?'将自动检查，退出时自动安装新版本。':'仅检查和下载，需手动确认安装。')))api('saveUpdates','',{UpdateFeed,UpdateKey,AutoUpdate})
})
on('cancelUpdate',()=>api('cancelUpdate'))
on('checkUpdates',()=>api('checkUpdates'))
on('disableUpdates',async()=>{if(await ask('取消订阅？','停止检查并取消待安装任务。已安装的应用不会改变。'))api('disableUpdates')})
on('installUpdate',async()=>{
 const u=current.Updates
 if(await discard()&&await ask('安装 '+u.Target+'？','将退出工作台，重新校验并安装。安装完成后请重新打开。')&&current.Updates.Digest===u.Digest)api('installUpdate',u.Digest)
})
on('copyLogs',()=>copy(current.History.join('\n')))
on('quit',async()=>{if(await discard())api('quit')})
window.requestQuit=async()=>{
 if(offline&&native){native.postMessage('interrupt');return}
 if(current?.Busy){toast('请先停止应用，或等待当前任务结束');return}
 if(await discard())api('quit')
}
$('select').onchange=()=>change($('select').value)
on('homeGuide',()=>$('guideStart').click())
on('newShortcut',()=>startImport(false))
on('usePreset',()=>startImport(false,true))
on('beginProject',()=>startImport(false))
on('tryExample',()=>startImport(true))
async function startImport(sample,templates=false){
 if(!current||current.Busy||!active(current)||!await discard())return
 if(sample&&!current.SampleDir)return toast('未找到计数器示例')
 edit(true,sample?current.SampleDir:'')
 if(sample){
 $('appTitle').value='本地计数器'
 $('Framework').value='http';$('Cache').value='off';$('DB').value='h2'
 $('SQL').value='seeds/visits.sql'
 $('templateList').value=String(builtins.findIndex(t=>t.Name==='Gradle 计数器 · H2'))
 templatePreview();syncQueue();previewBrand();dirty=true
 }
 $('templates').open=templates
 showStep(1)
 if(templates)$('templateList').focus()
 else if(!sample)$('source').focus()
}
on('add',async()=>{if(await discard()){edit(true);$('editBox').scrollIntoView();$('appTitle').focus()}})
on('cancel',async()=>{if(await discard())edit()})
on('retry',()=>$(current.Task==='start'?'start':current.Task==='publish'?'publish':'build').click())
on('copyDiagnosis',()=>copy([$('errorCode').textContent,$('cause').textContent,$('solution').textContent].join('\n')))
on('openDiagLog',()=>api('openDiagLog'))
on('openDiagLog2',()=>api('openDiagLog'))
const fileSize=n=>n<1024?n+' B':n<1048576?(n/1024).toFixed(1)+' KiB':(n/1048576).toFixed(1)+' MiB'
const choices=()=>Object.fromEntries(choiceKeys.map(k=>[k,$(k).value.trim()]))
let revision=0,checking=false
function syncQueue(){
 revision++
 const paths=$('SQL').value.split(/\r?\n/).map(s=>s.trim()).filter(Boolean)
 hide('sqlResult',true);$('queueList').replaceChildren()
 $('clearSQL').disabled=!paths.length
 function apply(items){
 $('SQL').value=items.join('\n');dirty=true;syncQueue()
 }
 paths.forEach((path,i)=>{
 const controls=make('div','','actions')
 const move=delta=>{const copy=paths.slice();copy.splice(i,1);copy.splice(i+delta,0,path);apply(copy)}
 controls.append(btn('上移',()=>move(-1),i===0),btn('下移',()=>move(1),i===paths.length-1),btn('移除',()=>apply(paths.filter((_,j)=>i!==j))))
 for(const b of controls.children)b.type='button'
 line('queueList',(i+1)+' · '+leafName(path),path,controls)
 })
}
on('clearSQL',()=>{$('SQL').value='';dirty=true;syncQueue()})
async function preview(trial){
 if(checking||current.Busy){toast('请等待当前任务完成');return}
 if(trial&&!await ask('在临时库中执行脚本？','只执行可信 SQL。试导入使用临时数据库，完成后清理，不会修改项目的运行数据。'))return
 const stamp=revision,box=$('sqlResult')
 checking=true
 if(guideStep)renderGuide(current,active(current))
 $('previewSQL').disabled=$('trialSQL').disabled=true
 box.className='';box.hidden=false;box.textContent=trial?'正在初始化临时数据库 并试导入…':'正在读取导入顺序…'
 try{
 const r=await fetch('api',{method:'POST',headers:{'X-Studio':'__TOKEN__'},body:JSON.stringify({Action:trial?'trialSQL':'previewSQL',Project:current.Book.Active,Source:$('source').value.trim(),Choices:choices()})})
 if(!r.ok)throw Error(await r.text())
 const x=await r.json()
 if(stamp!==revision)return
 const steps=x.Steps||[],tables=x.Tables||[]
 box.className=trial?'ok':''
 box.replaceChildren(make('b',(trial?'试导入成功 · ':'预览 · ')+x.Database+' · '+steps.length+' 段 · '+fileSize(steps.reduce((a,b)=>a+b.Bytes,0))))
 if(trial)box.append(make('p',tables.length+' 张表或视图　'+tables.join('、')))
 if(!$('SQL').value.trim()&&x.Inputs?.length){
 const b=btn('将自动识别的文件加入列表',()=>window.assignSQL(x.Inputs.join('\n')))
 b.type='button';box.append(make('p',''),b)
 }
 steps.forEach((s,i)=>line('sqlResult',(i+1)+' · '+s.Name,fileSize(s.Bytes)+'　建表 '+s.Creates+'　写入 '+s.Inserts+' 条语句',make('span',s.Reset?'含删除或清空':'已读取','tag '+(s.Reset?'warn':'good'))))
 box.append(make('p','语句数量按常见 SQL 格式估算。风险提示覆盖常见的删表、截断（DROP / TRUNCATE）及无条件或常见恒真条件 DELETE（含 WITH、EXPLAIN ANALYZE）；复杂表达式、触发器、存储过程或函数调用无法静态穷尽，请以人工核对与临时试导入为准。','sub'))
 }catch(e){if(stamp===revision){box.className='failed';box.textContent=e.message}}
 finally{checking=false;$('previewSQL').disabled=$('trialSQL').disabled=false;if(guideStep)renderGuide(current,active(current))}
}
on('previewSQL',()=>preview(false));on('trialSQL',()=>preview(true))
$('editForm').oninput=e=>{
 if(e.target.closest('#templates'))return
 if(e.target.id==='appTitle')autoTitle=''
 if(e.target.id==='Jar')autoJar=''
 dirty=true;previewBrand();syncQueue()
}
$('source').addEventListener('change',()=>{suggestTitle($('source').value.trim());previewBrand()})
async function saveProfile(){
 const body={Brand:branding(),Title:$('appTitle').value,Version:$('version').value,Source:$('source').value,Icon:$('icon').value,Online:$('online').checked,Full:$('full').checked,Central:$('central').checked,Choices:choices()}
 if(!await api(adding?'add':'save','',body))return false
 edit();return true
}
$('editForm').onsubmit=async e=>{
 e.preventDefault()
 if(guideStep){if(guideStep<5)$('guideNext').click();return}
 if(await saveProfile()){tab('pack');toast(current.Message)}
}
for(const id of ['build','publish'])on(id,async()=>{
 const p=active(current)
 if(dirty){tab('projects');toast('请先保存或取消项目设置');return}
 if(await ask('确认构建 '+p.Title+'？',p.Source+'\n会在副本中执行所需的构建脚本。仅使用可信源码、JAR 和 SQL。'+(p.Online?'允许联网下载依赖。':'使用本机依赖缓存。'))&&p.ID===current.Book.Active){
 if(JSON.stringify(p)!==JSON.stringify(active(current))){toast('项目设置已变化，请重新核对');return}
 api(id,'',{Force:$('force').checked,Sign:id==='publish'&&$('sign').checked})
 }
})
on('defaults',async()=>{if(await discard()&&await ask('切回内置演示版？','识别与导入设置将恢复自动，数据与构建目录会保留。')&&await api('defaults'))edit()})
on('reset',async()=>{const x=current;if(await ask('重置 '+x.Title+' 的数据？','将自动备份现有数据。输入 RESET 确认。',true)&&x.Book.Active===current.Book.Active)api('reset','RESET')})
if(native)text('dropHint','可拖入项目文件夹或可执行 JAR、WAR。换项目请用「添加项目」，以免混用数据。')
else text('dropHint','也可粘贴绝对路径。换项目请用「添加项目」，以免混用数据。')
api();setInterval(()=>api(),950)
