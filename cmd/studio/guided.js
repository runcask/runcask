function branding(){
 return Object.fromEntries(['Publisher','Splash','Welcome','Accent'].map(key=>[key,$(key.toLowerCase()).value.trim()]))
}
function theme(el,b){
 const color=/^#[0-9a-fA-F]{6}$/.test(b?.Accent)?b.Accent:'#10695c'
 const [r,g,v]=color.slice(1).match(/../g).map(x=>parseInt(x,16))
 el.style.backgroundColor=color
 el.style.color=(.299*r+.587*g+.114*v)>157?'#0e2029':'white'
}
function previewBrand(){
 const b=branding()
 theme($('brandCard'),b)
 text('brandApp',($('appTitle').value||'应用名称')+'  '+$('version').value)
 text('brandBy',b.Publisher)
 text('brandWelcome',b.Welcome||'欢迎安装此应用')
 text('brandSplash','启动时显示　'+(b.Splash||'正在准备本机服务…'))
}
function renderTools(x,p,old){
 const b=x.Brand||{}
 const start=x.Busy&&x.Task==='start'&&!x.URL
 hide('splashPanel',!start)
 if(start){
 theme($('splashPanel'),b)
 text('splashTitle',[x.Title,b.Publisher].filter(Boolean).join('  ·  '))
 text('splashText',b.Splash||'正在准备本机服务…')
 text('splashStage',x.Message)
 }
 if(!old||old.Welcome!==x.Welcome||old.Book.Active!==x.Book.Active||active(old)?.Icon!==p?.Icon||old.Version!==x.Version||JSON.stringify(old.Brand)!==JSON.stringify(b)){
 const url='mark/__TOKEN__?v='+Date.now()
 $('splashIcon').src=url;$('appMark').src=url
 }
 const branded=!!(p?.Icon||b.Publisher||b.Splash||b.Welcome||!p)
 hide('appMark',!branded)
 if(branded)text('edition',[b.Publisher,x.Version&&'v'+x.Version].filter(Boolean).join(' · '))
 if(!p&&x.Mode==='desktop'&&b.Accent){
 for(const id of ['start','enter'])theme($(id),b)
 }
 if(!p)return
 const plan=x.Install||[],corrupt=x.CorruptInstall||[],missing=(x.Checks||[]).filter(k=>!k.OK)
 const missingOnly=plan.filter(item=>!corrupt.includes(item))
 const planParts=[]
 if(missingOnly.length)planParts.push('缺失组件：'+missingOnly.join('、'))
 if(corrupt.length)planParts.push('校验异常：'+corrupt.join('、')+'（可自动备份旧文件并重新下载）')
 text('toolPlan',plan.length?'可自动处理　'+planParts.join('；')+'。会先列出改动供你确认。':missing.length?'请按下方路径补齐或修复组件，然后重新检查。':'当前项目所需的工具路径均已找到。')
 text('installTools',corrupt.length?(missingOnly.length?'配置工具并修复异常文件':'备份异常文件并重新下载'):'自动配置缺失工具')
 hide('installTools',!plan.length)
 $('installTools').disabled=x.Busy
 $('auditSource').disabled=x.Busy;$('auditBundle').disabled=x.Busy||x.NeedsBuild
 $('force').disabled=x.Busy
 $('sign').disabled=x.Busy||!x.CanSign
 if(old?.Book.Active!==x.Book.Active||!x.CanSign)$('sign').checked=false
 text('signHint',x.CanSign?'已配置签名工具。请仅为已审查的项目签名。':'当前将导出未签名试用包。正式签名需配置 osslsigncode、PFX 和口令文件。')
 if(old?.Book.Active!==x.Book.Active)$('force').checked=false
 text('reuseInfo',p.Reused?.length?'上次复用了'+p.Reused.join('、')+'。依赖或外部环境变化时建议强制重建。':'默认按内容增量构建。更新了外部依赖或环境变量时，请强制重建。')
 if(x.Task==='build'||x.Task==='publish'){if(x.Busy)$('force').checked=false}
 if(old?.Book.Active!==x.Book.Active||old?.RiskScope!==x.RiskScope||JSON.stringify(old?.Risk)!==JSON.stringify(x.Risk)){
 const r=x.Risk
 $('riskList').replaceChildren()
 text('riskSummary',r?x.RiskScope+' · 已检查 '+r.Scanned+' 份资源　'+r.Blocked+' 项风险　'+r.Warnings+' 项提示'+(r.Blocked+r.Warnings>60?'（仅列出 60 项）':''):'')
 for(const f of r?.Findings||[])line('riskList',f.Rule,f.File+' · 第 '+f.Line+' 行',make('span',f.Block?'需处理':'请复核','tag '+(f.Block?'bad':'warn')))
 }
}
for(const id of ['auditBundle','auditSource'])on(id,()=>api(id))
on('installTools',async()=>{
 const list=current.Install||[],corrupt=current.CorruptInstall||[],id=list.join(','),project=current.Book.Active
 if(!list.length)return
 if(dirty){toast('请先保存设置，再按最新的识别结果安装工具');return}
 const title=corrupt.length?'备份异常文件并重新下载组件？':'安装以下缺失组件？'
 const backupNote=corrupt.length?'\n\n以下本地文件校验异常：'+corrupt.join('、')+'。\n将先联网下载官方版本并核对 SHA-256；校验通过后把原异常文件改名备份为 *.corrupt-*（不直接覆盖），再写入新文件。':''
 const extraToolNote=current.Platform==='windows'?'Windows 离线运行库、Gradle、PostgreSQL 与 JDBC 驱动由内置纯 Go 下载器校验 SHA-256；其余本机开发工具（如 JDK / Maven / Node）请按路径安装。':'Windows 离线运行库、Gradle、PostgreSQL、JDBC 驱动和 Java 8 / 21 / 25 运行库均校验 SHA-256。其余工具使用 Homebrew。不会主动启动系统服务。'
 if(!await ask(title,list.join('、')+backupNote+'\n\n将联网下载。'+extraToolNote))return
 if(project===current.Book.Active&&id===(current.Install||[]).join(',')&&corrupt.join(',')===(current.CorruptInstall||[]).join(','))api('installTools',id,{BackupCorrupt:corrupt.length>0})
 else toast('安装清单发生变化，请重新确认')
})

let guideStep=0,moving=false,guideID='',exportAtStart=''
const titles=['选择工程','检查构建环境','初始化数据库','安装与启动画面','生成安装包']
const instructions=[
 '',
 '如果识别结果有误，请展开「项目识别与启动设置」修改。',
 '不使用数据库时可直接继续。更换数据库后，请先检查驱动再试导入。',
 '以下设置均可选，留空会使用默认值。',
 '点「构建并导出 EXE」生成 Windows 安装包。制作 Mac 应用时，先点「仅构建」，再点「导出 macOS 应用」。'
]
function closeGuide(){
 guideStep=0;delete document.body.dataset.guide
 hide('guidePanel',true);hide('guideActions',true)
 $('guideStart').classList.remove('on')
 $('select').disabled=!!current?.Busy
}
function showStep(n){
 guideStep=n;document.body.dataset.guide=String(n)
 guideID=current.Book.Active
 document.querySelectorAll('article').forEach(a=>a.classList.remove('active'))
 document.querySelectorAll('nav button').forEach(b=>{b.classList.toggle('on',b.id==='guideStart');if(b.id==='guideStart')b.setAttribute('aria-current','page');else b.removeAttribute('aria-current')})
 text('title','打包向导')
 hide('guidePanel',false);hide('guideActions',false)
 hide('guideRecheckBox',n!==2&&n!==3);text('guideRecheck',n===3?'保存数据库设置并检查驱动':'保存识别设置并重新检查');hide('guidePick',n!==1);hide('guideReview',n!==5)
 text('guideStep','第 '+n+' 步，共 5 步');text('guideTitle',titles[n-1]);text('guideInfo',instructions[n-1])
 text('guideNote',n===1?'退出向导会保留已保存的设置。':'')
 ;[...$('guideTrail').children].forEach((el,i)=>{
 el.className=i+1===n?'here':i<n?'done':''
 if(i+1===n)el.setAttribute('aria-current','step');else el.removeAttribute('aria-current')
 })
 if(n===2)$('adapter').open=!!current.Scanned?.Findings?.some(f=>f.Level==='error')
 if(n===3)$('import').open=true
 if(n===4){$('brand').open=true;previewBrand()}
 if(n===5)exportAtStart=active(current).Exports?.[0]?.Name||''
 renderGuide(current,active(current))
 window.scrollTo(0,0)
}
function renderGuide(x,p,old){
 if(!p||guideID!==x.Book.Active&&!moving){tab('projects');return}
 const busy=moving||x.Busy||checking
 for(const key of ['guideNext','guidePrev','guideCurrent','guideNew','guideExit','guideRecheck'])$(key).disabled=busy
 $('select').disabled=true
 hide('guideCurrent',x.Welcome)
 if(guideStep===1){
 text('guideTitle',adding?'导入新项目':'确认当前工程')
 text('guideInfo',adding?'选择项目文件夹后会自动识别框架和依赖。':'每个项目都有独立的数据目录。')
 $('guideCurrent').classList.toggle('on',!adding);$('guideNew').classList.toggle('on',adding)
 hide('guidePick',!!x.Welcome)
 }
 hide('guidePrev',guideStep===1)
 text('guideNext',guideStep===5?'构建并导出 EXE':guideStep===1&&adding?'添加并识别':'保存并继续')
 if(guideStep===2&&!busy)text('guideNote',x.Scanned?.Findings?.some(f=>f.Level==='error')?'请核对下方识别结果。数据库问题可在下一步处理。':'')
 const problem=x.Scanned?.Findings?.find(f=>f.Level==='error')
 if(guideStep===2||guideStep===3){
 const scan=x.Scanned
 const summary=guideStep===2?[engineLabel(scan),runtime(scan),scan?.Adapt?.Entry].filter(Boolean).join('   ·   '):scan?.Database?dbLabel(scan)+'   ·   '+scan.Database:'未配置数据库'
 text('guideResult',!scan?'等待识别':problem?'请核对识别提示':summary)
 }
 if(guideStep===3)text('guideNote',problem?problem.Message:x.Scanned?.Database?'上次识别到 '+x.Scanned.Database+'，共 '+(x.Scanned.Scripts||[]).length+' 段 SQL。':'未识别到数据库。可保持自动，或指定数据库类型。')
 if(guideStep===5){
 const scan=x.Scanned,err=scan?.Findings?.filter(v=>v.Level==='error')||[]
 const missing=(x.Checks||[]).filter(c=>!c.OK&&c.Group!=='运行').map(c=>c.Label)
 const list=[p.Title+'  v'+p.Version+'  ·  '+(p.Brand?.Publisher||'未填写发布方'),err.length?err.map(f=>f.Message).join('  '):scan?describe(scan):'等待扫描',p.Full?'携带完整 Windows 组件':'按需精简 Windows 组件',missing.length?'请核对环境中的缺项　'+missing.join('、'):'构建与导出组件已找到']
 if(p.Exports?.[0]?.Name&&p.Exports[0].Name!==exportAtStart){
 list.unshift('已生成　'+p.Exports[0].Name+'。可在下方校验和定位文件。')
 text('guideNext','完成')
 }else $('guideNext').disabled=busy||$('publish').disabled
 text('guideReview',list.join('\n'))
 }
}
on('guideStart',async()=>{
 if(!current||current.Busy||!active(current))return toast('请先等待当前任务完成')
 if(!await discard())return
 edit(!!current.Welcome);showStep(1)
})
on('guideNew',async()=>{if(await discard()){edit(true);$('appTitle').focus();renderGuide(current,active(current))}})
on('guideCurrent',async()=>{if(await discard()){edit();renderGuide(current,active(current))}})
on('guideExit',async()=>{if(await discard()){edit();tab('home')}})
on('guidePrev',async()=>{if(guideStep>1&&await discard()){edit();showStep(guideStep-1)}})
on('guideRecheck',async()=>{
 const step=guideStep
 if(moving||checking||current.Busy||![2,3].includes(step))return
 moving=true;renderGuide(current,active(current))
 try{
 if(dirty&&!await saveProfile())return
 if(await api('refresh')&&guideStep===step){
 showStep(step)
 if(step===3&&current.Install?.length)$('env').scrollIntoView({block:'center'})
 toast(current.Install?.length?'请在本机工具清单中确认缺失组件':'已重新识别并检查本机工具')
 }
 }finally{moving=false;if(guideStep)renderGuide(current,active(current))}
})
on('guideNext',async()=>{
 if(moving||!guideStep||checking||current.Busy)return
 if(guideStep===5){
 const recent=active(current).Exports?.[0]?.Name
 if(recent&&recent!==exportAtStart)tab('pack')
 else $('publish').click()
 return
}
 if(!$('editForm').reportValidity())return
 const step=guideStep
 moving=true;renderGuide(current,active(current))
 try{
 if(adding||dirty){if(!await saveProfile())return}
 else if(step<=2&&!await api('refresh'))return
 if(!guideStep)return
 const issues=current.Scanned?.Findings?.filter(f=>f.Level==='error')||[]
 if(step===2&&issues.some(f=>!/(SQL|DATABASE|MYSQL|^DB)/.test(f.Code))){showStep(2);toast('请先修正源码识别问题');return}
 if(step===3&&current.Scanned?.DBKind&&current.Install?.includes(current.Scanned.DBKind)&&!issues.length){
 $('env').scrollIntoView({block:'center'});toast('请先在本页配置缺失的数据库驱动');return
 }
 if(step===3&&issues.length){
 if(issues.some(f=>!/(SQL|DATABASE|MYSQL|^DB)/.test(f.Code)))showStep(2)
 else $('import').open=true
 toast(issues[0].Message);return
 }
 showStep(step+1)
 }finally{moving=false;if(guideStep)renderGuide(current,active(current))}
})
