import { useCallback, useEffect, useState, useRef, type FormEvent } from 'react'
import mark from '../../assets/branding/proxbottom-mark.svg'
import brand from '../../assets/branding/proxbottom-brand.png'
import { ProxmoxPanel } from './Proxmox'
import { DockerHosts,GuestConnection,useDiscoveredHosts,guestPath,type Guest } from './DiscoveredHosts'
import { FileEditor } from './FileEditor'
import {OperationDialog,CreateStack,type Action,actionLabels} from './Operations'
import { Activity } from './Activity'
import { Dashboard, Navigation, type View } from './Dashboard'
import { BulkConnect } from './BulkConnect'
import { AddHost, Configure, UpdateDialog, ScheduleDialog, PublicKeyDialog, Modal } from './Dialogs'
import { request, message, hostPath, formatTime, formatSchedule, type Api, type Host, type Inventory, type Stack, type Container, type Job, type Schedule } from './api'

type Dialog = {type:'container';container:Container}|{type:'operation';action:Action;project?:string}|{type:'create-stack'}|{type:'host';guest?:Guest}|{type:'configure';stack?:Stack}|{type:'update'|'schedule'|'files';stack:Stack}|{type:'key';initial:string}|{type:'remove';name:string}|{type:'bulk';guests:Guest[]}

function publishedPorts(c:Container){
 return Object.entries(c.ports||{}).flatMap(([port,bindings])=>(bindings||[]).map(b=>`${b.HostIp.includes(':')?'['+b.HostIp+']':b.HostIp}:${b.HostPort} → ${port}`))
}
function Containers({items,open}:{items:Container[];open:(dialog:Dialog)=>void}){
 const [query,setQuery]=useState(''),[filter,setFilter]=useState('all')
 const visible=items.filter(c=>(filter==='all'||filter==='running'&&c.state==='running'||filter==='stopped'&&c.state!=='running'||filter==='unhealthy'&&c.health==='unhealthy')&&[c.name,c.image,c.service,publishedPorts(c).join(' ')].join(' ').toLowerCase().includes(query.toLowerCase()))
 return <>{items.length>1&&<div className="container-filters"><input aria-label="Search containers" placeholder="Search containers…" value={query} onChange={e=>setQuery(e.target.value)}/><select aria-label="Filter container status" value={filter} onChange={e=>setFilter(e.target.value)}><option value="all">All states</option><option value="running">Running</option><option value="stopped">Not running</option><option value="unhealthy">Unhealthy</option></select></div>}<div className="container-table"><table><thead><tr><th>Containers ({visible.length})</th><th>Image</th><th>Published ports</th><th>Status</th></tr></thead><tbody>{visible.map(c=><tr key={c.id}><td><span className={'state-dot '+(c.state==='running'&&c.health!=='unhealthy'?'good':'attention')}/><button className="text-button" onClick={()=>open({type:'container',container:c})}>{c.name}</button></td><td className="image-cell">{c.image}</td><td className="image-cell">{publishedPorts(c).map(p=><div key={p}>{p}</div>)}{!publishedPorts(c).length&&'—'}</td><td><span className={'state '+(c.state==='running'&&c.health!=='unhealthy'?'good':'attention')}>{c.health||c.state}</span></td></tr>)}</tbody></table>{visible.length===0&&<p className="muted small table-empty">No matching containers.</p>}</div></>
}
function ContainerDetails({api,host,container:c,close}:{api:Api;host:string;container:Container;close:()=>void}){
 const [logs,setLogs]=useState<string|null>(null),[stats,setStats]=useState<{cpu:string;memory:string;memory_percent:string}|null>(null),[error,setError]=useState(''),[busy,setBusy]=useState(false)
 const path=hostPath(host)+'/containers/'+encodeURIComponent(c.id)
 const load=async(kind:'logs'|'stats')=>{setBusy(true);setError('');try{if(kind==='logs')setLogs((await api<{logs:string}>(path+'/logs')).logs);else setStats(await api<{cpu:string;memory:string;memory_percent:string}>(path+'/stats'))}catch(e){setError(message(e))}finally{setBusy(false)}}
 return <Modal title={c.name} close={close}><div className="form"><dl><dt>Image</dt><dd>{c.image}</dd><dt>State</dt><dd>{c.health||c.state}</dd><dt>Container ID</dt><dd>{c.id}</dd><dt>Published ports</dt><dd>{publishedPorts(c).join(', ')||'None'}</dd></dl><div className="container-filters"><button className="secondary" disabled={busy} onClick={()=>void load('stats')}>Get CPU / RAM</button><button className="secondary" disabled={busy} onClick={()=>void load('logs')}>Get latest logs</button></div>{stats&&<p>CPU: {stats.cpu} · RAM: {stats.memory} ({stats.memory_percent})</p>}{error&&<p role="alert" className="error">{error}</p>}{logs!==null&&<><p className="muted small">Latest 200 lines; may contain sensitive information. Not saved by ProxBottom.</p><pre className="container-logs">{logs||'No log output.'}</pre></>}<footer><button className="secondary" onClick={close}>Close</button></footer></div></Modal>
}
function StackCard({stack,schedule,job,open}:{stack:Stack;schedule?:Schedule;job?:Job;open:(dialog:Dialog)=>void}){
 const [expanded,setExpanded]=useState(true)
 const ready=stack.context?.source==='manual'&&stack.context.env_context_known
 const busy=job?.status==='queued'||job?.status==='running'
 return <article className="stack"><div className="stack-head"><button className="stack-title" aria-expanded={expanded} onClick={()=>setExpanded(x=>!x)}><span className={'chevron '+(expanded?'expanded':'')}>›</span><span><strong>{stack.project}</strong><small>{stack.context?.config_files.join(' · ')||'Compose path not detected'}</small></span></button><div className="stack-actions"><button className="secondary" disabled={busy} onClick={()=>open({type:'configure',stack})}>Configure</button><button className="secondary" disabled={!stack.context} title={!stack.context?'Configure the Compose path first':undefined} onClick={()=>open({type:'files',stack})}>Edit files</button><button className="primary" disabled={!ready||busy} title={!ready?'Confirm the Compose configuration first':undefined} onClick={()=>open({type:'update',stack})}>{busy?'Updating…':'Update stack'}</button><select aria-label={'Manage '+stack.project} value="" disabled={!ready||busy} onChange={e=>{if(e.target.value)open({type:'operation',project:stack.project,action:e.target.value as Action})}}><option value="">Actions</option>{(['up','down','start','stop','restart'] as Action[]).map(a=><option key={a} value={a}>{actionLabels[a]}</option>)}</select><button className="pink" disabled={!ready||busy} onClick={()=>open({type:'schedule',stack})}>Schedule</button></div></div>
 <div className="stack-meta"><span>Schedule: {schedule?<><strong>{formatSchedule(schedule)}</strong><span className="pill">Active</span><small>Next: {formatTime(schedule.next_at,schedule.timezone||undefined)}{schedule.timezone&&' ('+schedule.timezone+')'}</small></>:'Off'}</span><span>Last update: {job?<><span className={'job-status '+job.status}>{job.status}</span> {formatTime(job.finished_at||job.created_at)}</>:'Never'}</span></div>
 {!ready&&<p className="notice">{stack.warning||'Confirm the Compose configuration before enabling updates.'}</p>}
 {expanded&&<Containers items={stack.containers} open={open}/>}</article>
}
function Login({onLogin}:{onLogin:(token:string)=>void}){
 const [password,setPassword]=useState(''),[error,setError]=useState(''),[busy,setBusy]=useState(false)
 const submit=async(e:FormEvent)=>{e.preventDefault();setBusy(true);setError('');try{const data=await request<{token:string}>('/api/login','','POST',{password});setPassword('');onLogin(data.token)}catch(e){setError(message(e))}finally{setBusy(false)}}
 return <main className="login-page"><section className="login"><img src={brand} alt="ProxBottom — A dependable bottom for your homelab."/><form className="form" onSubmit={submit}><h1>Sign in</h1><label>Admin password<input required type="password" autoComplete="current-password" autoFocus value={password} onChange={e=>setPassword(e.target.value)}/></label>{error&&<p className="error" role="alert">{error}</p>}<button className="primary" disabled={busy}>{busy?'Signing in…':'Sign in'}</button></form></section></main>
}
export function App(){
 const [view,setView]=useState<View>('dashboard')
 const [pveTarget,setPVETarget]=useState('')
 const [hostsReady,setHostsReady]=useState(false),[activityReady,setActivityReady]=useState(false),[hostError,setHostError]=useState(''),[activityError,setActivityError]=useState('')
 const [token,setToken]=useState(()=>sessionStorage.getItem('proxbottom-session')||'')
 const [all,setAll]=useState<Host[]>([]),[selected,setSelected]=useState(''),[inventory,setInventory]=useState<Inventory|null>(null),[jobs,setJobs]=useState<Job[]>([]),[schedules,setSchedules]=useState<Schedule[]>([])
 const [bulkServer,setBulkServer]=useState('')
 const [pending,setPending]=useState(''),[linkBusy,setLinkBusy]=useState(false),[linkError,setLinkError]=useState('')
 const [dialog,setDialog]=useState<Dialog|null>(null),[loading,setLoading]=useState(false),[error,setError]=useState(''),[notice,setNotice]=useState(''),[removeBusy,setRemoveBusy]=useState(false),[removeError,setRemoveError]=useState('')
 const signIn=(t:string)=>{sessionStorage.setItem('proxbottom-session',t);setToken(t)}
 const logoutLocal=useCallback(()=>{sessionStorage.removeItem('proxbottom-session');setToken('');setAll([]);setSelected('');setPending('');setBulkServer('');setLinkError('');setInventory(null);setDialog(null);setError('');setNotice('');setView('dashboard');setPVETarget('');setHostsReady(false);setActivityReady(false);setHostError('');setActivityError('');setJobs([]);setSchedules([])},[])
 const api:Api=useCallback(async<T,>(path:string,method='GET',body?:unknown,signal?:AbortSignal):Promise<T>=>{try{return await request<T>(path,token,method,body,signal)}catch(e){if(message(e)==='Sign in required')logoutLocal();throw e}},[token,logoutLocal])
 const discovery=useDiscoveredHosts(api,!!token&&view!=='proxmox')
 const allGuests=discovery.groups.flatMap(g=>g.guests)
 const pendingGuest=allGuests.find(g=>g.key===pending)
 const bulkGuests=allGuests.filter(g=>g.status==='running'&&!g.dockerHost)
 useEffect(()=>{
  if(!bulkServer||view!=='docker'||discovery.loading||!discovery.groups.some(g=>g.name===bulkServer))return
  const guests=bulkGuests.filter(g=>g.server===bulkServer);setBulkServer('');if(guests.length)setDialog({type:'bulk',guests})
 },[view,discovery.loading,discovery.groups,bulkServer])
 const loadHosts=useCallback(async()=>{try{const data=await api<Host[]>('/api/hosts');setAll(data);setSelected(old=>data.some(h=>h.name===old)?old:data[0]?.name||'');setHostsReady(true);setHostError('')}catch(e){setHostError(message(e));setError(message(e))}},[api])
 const loadActivity=useCallback(async()=>{try{const [j,s]=await Promise.all([api<Job[]>('/api/jobs'),api<Schedule[]>('/api/schedules')]);setJobs(j);setSchedules(s);setActivityReady(true);setActivityError('')}catch(e){setActivityError(message(e));setError(message(e))}},[api])
 const dockerChanged=useCallback(()=>{void loadHosts();void loadActivity()},[loadHosts,loadActivity])
 useEffect(()=>{if(!token)return;void loadHosts();const timer=window.setInterval(()=>void loadHosts(),5000);return()=>window.clearInterval(timer)},[token,loadHosts])
 const previousView=useRef<View>('dashboard')
 useEffect(()=>{if(token&&view==='dashboard'&&previousView.current==='docker')void discovery.refresh();previousView.current=view},[token,view,discovery.refresh])
 const dockerHostNames=all.map(h=>h.name).sort().join('\n')
 useEffect(()=>{if(token&&view==='docker')void discovery.refresh()},[token,view,dockerHostNames,discovery.refresh])
 const refreshInventory=useCallback(async(name:string,signal?:AbortSignal)=>{if(!name)return;setLoading(true);setError('');try{const data=await api<Inventory>(hostPath(name)+'/inventory','GET',undefined,signal);if(!signal?.aborted)setInventory(data)}catch(e){if(!signal?.aborted)setError(message(e))}finally{if(!signal?.aborted)setLoading(false)}},[api])
 useEffect(()=>{if(!token)return;void loadActivity();const timer=window.setInterval(()=>void loadActivity(),3000);return()=>window.clearInterval(timer)},[token,loadHosts,loadActivity])
 useEffect(()=>{setInventory(null);setError('');setNotice('');if(!token||view!=='docker'||!selected||pending){setLoading(false);return}const c=new AbortController();void refreshInventory(selected,c.signal);return()=>c.abort()},[selected,token,pending,refreshInventory,view])
 const latestFinished=jobs.find(j=>j.host===selected&&j.finished_at)?.finished_at
 useEffect(()=>{if(token&&view==='docker'&&selected&&latestFinished&&!pending){const c=new AbortController();void refreshInventory(selected,c.signal);return()=>c.abort()}},[latestFinished,token,selected,pending,refreshInventory,view])
 const changeView=(next:View)=>{setDialog(null);if(next==='proxmox')setPVETarget('');setView(next)}
 const navigation=<Navigation view={view} change={changeView}/>
 const close=()=>setDialog(null)
 const afterChange=(text:string,refresh=false)=>{close();setNotice(text);void loadActivity();if(refresh)void refreshInventory(selected)}
 const host=pendingGuest?undefined:all.find(h=>h.name===selected)
 const chooseHost=(name:string)=>{setSelected(name);setPending('');setLinkError('');setDialog(null)}
 const chooseGuest=(g:Guest)=>{setPending(g.key);setSelected('');setLoading(false);setError('');setNotice('');setLinkError('');setDialog(null)}
 const linkGuest=async(g:Guest,name:string)=>{
  setLinkBusy(true);setLinkError('')
  try{await api(guestPath(g)+'/link','PUT',{ssh_host:name});chooseHost(name);void discovery.refresh()}
  catch(e){setLinkError(message(e))}
  finally{setLinkBusy(false)}
 }
 const guestName=(g:Guest)=>{
  if(/^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$/.test(g.name)&&!all.some(h=>h.name===g.name))return g.name
  const alternative=g.server.slice(0,45)+'-'+g.vmid
  return all.some(h=>h.name===alternative)?'':alternative
 }
 useEffect(()=>{
  if(!discovery.loading&&view==='docker'&&pending&&!pendingGuest)setPending('')
 },[discovery.loading,view,pending,pendingGuest])

 if(!token)return <Login onLogin={signIn}/>
 return <div className="app-shell"><header className="top-bar"><div className="wordmark"><img src={mark} alt=""/><div className="wordmark-text"><span>Prox<span>Bottom</span></span><small>A dependable bottom for your homelab.</small></div></div><div className="top-actions">{view==='docker'&&<button className="secondary accent" onClick={()=>setDialog({type:'host'})}>＋ Add host</button>}<button className="text-button" onClick={()=>{void api('/api/logout','POST').catch(()=>{});logoutLocal()}}>Sign out</button></div></header>
 {view==='dashboard'?<div className="workspace"><aside className="hosts">{navigation}</aside><Dashboard groups={discovery.groups} hosts={all} jobs={jobs} schedules={schedules} discoveryLoading={discovery.loading} discoveryReady={discovery.ready} discoveryError={discovery.error} hostsReady={hostsReady} activityReady={activityReady} hostError={hostError} activityError={activityError} refresh={async()=>{await Promise.all([loadHosts(),loadActivity(),discovery.refresh()])}} openProxmox={name=>{setPVETarget(name||'');setView('proxmox')}} openDocker={name=>{if(name)chooseHost(name);setView('docker')}}/></div>:view==='proxmox'?<ProxmoxPanel navigation={navigation} initialHost={pveTarget} api={api} dockerHosts={all} dockerChanged={dockerChanged} openDocker={name=>{chooseHost(name);setView('docker')}} onboardDocker={name=>{setBulkServer(name);setView('docker')}}/>:<div className="workspace"><aside className="hosts">{navigation}<div className="rail-title"><h2>Hosts</h2><button className="secondary small" onClick={()=>{void loadHosts();void discovery.refresh();if(host)void refreshInventory(selected);void loadActivity()}} disabled={loading||discovery.loading}>↻ Refresh</button></div>{bulkGuests.length>0&&<button className="secondary bulk-start" onClick={()=>setDialog({type:'bulk',guests:bulkGuests})}>Connect LXCs ({bulkGuests.length})</button>}<DockerHosts hosts={all} groups={discovery.groups} selected={pendingGuest?'':selected} pending={pending} chooseHost={chooseHost} chooseGuest={chooseGuest}/>{discovery.loading&&<p className="muted small no-hosts">Discovering LXCs…</p>}{discovery.error&&<p className="muted small no-hosts" role="alert">Proxmox discovery unavailable</p>}{!discovery.loading&&!discovery.groups.length&&all.length===0&&<p className="muted small no-hosts">No hosts added yet.</p>}</aside>
 <main className="main-content"><div className="main-heading"><div><h1>{pendingGuest?pendingGuest.name:'Stacks'}</h1>{pendingGuest&&<p className="muted small">{pendingGuest.server} · {pendingGuest.node} · LXC {pendingGuest.vmid} · {pendingGuest.status}</p>}{host&&<p className="muted small">{host.name} · {host.address}:{host.port}{loading?' · Discovering…':inventory?' · '+new Date(inventory.discovered_at).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'}):''}</p>}</div>{host&&<div className="heading-actions"><button className="secondary" onClick={()=>setDialog({type:'create-stack'})}>＋ Create stack</button><button className="secondary" onClick={()=>setDialog({type:'configure'})}>Register stack</button><select aria-label="Host maintenance" value="" onChange={e=>{if(e.target.value)setDialog({type:'operation',action:e.target.value as Action})}}><option value="">Maintenance</option><option value="os-update">Update OS</option><option value="install-tools">Install tools</option></select>{host.auth==='key'&&<button className="secondary" onClick={()=>setDialog({type:'key',initial:''})}>Public key</button>}<button className="text-button muted" onClick={()=>{setRemoveError('');setDialog({type:'remove',name:selected})}}>Remove host</button></div>}</div>
 {!pendingGuest&&error&&<p className="error" role="alert">{error}</p>}{!pendingGuest&&notice&&<p className="success" role="status">{notice}</p>}
 {pendingGuest&&linkError&&<p className="error" role="alert">{linkError}</p>}
 {pendingGuest?<GuestConnection key={pendingGuest.key} guest={pendingGuest} busy={linkBusy} hosts={all.filter(h=>!allGuests.some(g=>g.dockerHost===h.name))} connect={()=>setDialog({type:'host',guest:pendingGuest})} link={name=>void linkGuest(pendingGuest,name)}/>:!host?<div className="empty"><img src={mark} alt=""/><h2>{allGuests.length?'Select an LXC':'Add your first host'}</h2><p>{allGuests.length?'Choose a discovered LXC in the sidebar to connect Docker.':'Connect over SSH. ProxBottom will discover its existing Compose stacks.'}</p><button className="primary" onClick={()=>setDialog({type:'host'})}>＋ Add host</button></div>:inventory?.host===selected?<>{inventory.stacks.length===0&&<section className="empty compact"><h2>No Compose stacks found</h2><p>Register the Compose path manually if needed.</p><button className="secondary" onClick={()=>setDialog({type:'configure'})}>Register stack</button></section>}{inventory.stacks.map(stack=><StackCard key={selected+'/'+stack.project} stack={stack} schedule={schedules.find(s=>s.host===selected&&s.project===stack.project)} job={jobs.find(j=>j.host===selected&&j.project===stack.project)} open={setDialog}/>)}{inventory.standalone.length>0&&<section className="stack"><h2 className="section-heading">Standalone containers</h2><p className="muted small">Not managed by Compose. Updates are unavailable.</p><Containers items={inventory.standalone} open={setDialog}/></section>}</>:loading?<p className="muted">Discovering stacks…</p>:<button className="secondary" onClick={()=>void refreshInventory(selected)}>Retry discovery</button>}
 <Activity jobs={jobs}/></main></div>}
 {dialog?.type==='container'&&<ContainerDetails api={api} host={selected} container={dialog.container} close={close}/>}
 {dialog?.type==='operation'&&<OperationDialog api={api} host={selected} project={dialog.project} action={dialog.action} close={close} saved={()=>afterChange('Operation queued. Follow progress in Activity.')}/>}
 {dialog?.type==='create-stack'&&<CreateStack api={api} host={selected} close={close} saved={()=>afterChange('Compose stack created.',true)}/>}
 {dialog?.type==='bulk'&&<BulkConnect api={api} guests={dialog.guests} hosts={all} close={close} completed={(name)=>{if(name){setPending('');setSelected(name)}void loadHosts();void discovery.refresh()}}/>}
 {dialog?.type==='host'&&<AddHost api={api} close={close} initialName={dialog.guest?guestName(dialog.guest):''} addressLookup={dialog.guest?guestPath(dialog.guest)+'/addresses':undefined} added={(h,key)=>{
  const guest=dialog.guest
  setAll(prev=>[...prev,h]);setSelected(h.name);setPending('');if(key)setDialog({type:'key',initial:key});else close();void loadHosts()
  if(guest)void api(guestPath(guest)+'/link','PUT',{ssh_host:h.name}).then(()=>discovery.refresh()).catch(e=>setError('Docker host was added but could not be linked to LXC: '+message(e)))
 }}/>}
 {dialog?.type==='configure'&&<Configure api={api} host={selected} stack={dialog.stack} close={close} saved={()=>afterChange('Compose configuration saved.',true)}/>}
 {dialog?.type==='files'&&<FileEditor api={api} host={selected} stack={dialog.stack} close={close} scheduleActive={schedules.some(s=>s.host===selected)}/>}
 {dialog?.type==='update'&&<UpdateDialog api={api} host={selected} stack={dialog.stack} close={close} saved={()=>afterChange('Update queued. Follow progress in Activity.')}/>}
 {dialog?.type==='schedule'&&<ScheduleDialog api={api} host={selected} stack={dialog.stack} schedule={schedules.find(s=>s.host===selected&&s.project===dialog.stack.project)} close={close} saved={()=>afterChange('Schedule saved.')}/>}
 {dialog?.type==='key'&&<PublicKeyDialog api={api} host={selected} initial={dialog.initial} close={()=>{close();void refreshInventory(selected)}}/>}
 {dialog?.type==='remove'&&<Modal title={'Remove '+dialog.name+'?'} close={()=>{if(!removeBusy)close()}}><div className="form"><p>Remove the saved Docker connection from ProxBottom. This clears its saved login, stack configuration, schedules, completed activity and LXC link.</p><p className="warning">This does not delete, stop or restart the LXC, its Docker containers, images, files or volumes. You can add the host again afterward. If you installed a generated SSH key, remove that public key on the target separately if you no longer want it authorized.</p>{removeError&&<p className="error" role="alert">{removeError}</p>}<footer><button className="secondary" onClick={close} disabled={removeBusy}>Cancel</button><button className="primary" disabled={removeBusy} onClick={async()=>{const name=dialog.name;setRemoveBusy(true);setRemoveError('');try{await api(hostPath(name),'DELETE');setAll(old=>old.filter(h=>h.name!==name));setJobs(old=>old.filter(j=>j.host!==name));setSchedules(old=>old.filter(s=>s.host!==name));setSelected('');setPending('');setInventory(null);close();await loadHosts();void discovery.refresh();void loadActivity()}catch(e){setRemoveError(message(e))}finally{setRemoveBusy(false)}}}>{removeBusy?'Removing…':'Remove connection'}</button></footer></div></Modal>}
 </div>
}
