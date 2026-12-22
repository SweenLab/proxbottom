import {NumericInput} from './NumericInput'
import { useCallback, useEffect, useState, type FormEvent, type ReactNode } from 'react'
import {CreateLXCDialog,BackupDialog,DeleteLXCDialog} from './PVEOperations'
import {OperationDialog,type Action} from './Operations'
import { Modal } from './Dialogs'
import { message, type Api, type Host } from './api'

type PVEHost={name:string;address:string;port:number;token_id:string;fingerprint:string}
type LXC={vmid:number;name:string;status:string;cpus:number;mem:number;maxmem:number}
type Node={node:string;status:string;lxcs:LXC[]}
type Target={node:string;lxc:LXC;action:'start'|'shutdown'|'reboot'}
type Link={node:string;vmid:number;ssh_host:string}
type TaskState={node:string;upid:string;target:string;status:string}
const path=(name:string)=>'/api/proxmox/'+encodeURIComponent(name)
const verbs={start:'Start',shutdown:'Shut down',reboot:'Restart'} as const
type LXCSort='vmid-asc'|'vmid-desc'|'name-asc'|'name-desc'|'running-first'
const sortLXCs=(lxcs:LXC[],order:LXCSort)=>[...lxcs].sort((a,b)=>{
 const byID=a.vmid-b.vmid
 switch(order){
  case 'vmid-desc':return -byID
  case 'name-asc':return (a.name||'').localeCompare(b.name||'',undefined,{numeric:true,sensitivity:'base'})||byID
  case 'name-desc':return (b.name||'').localeCompare(a.name||'',undefined,{numeric:true,sensitivity:'base'})||byID
  case 'running-first':return Number(b.status==='running')-Number(a.status==='running')||byID
  default:return byID
 }
})
const fmtMemory=(bytes:number)=>(bytes/1024/1024/1024).toFixed(1)+' GiB'

function AddPVE({api,close,saved}:{api:Api;close:()=>void;saved:(name:string,onboard:boolean)=>void}){
 const [onboard,setOnboard]=useState(true)
 const [mode,setMode]=useState<'automatic'|'manual'>('automatic')
 const [name,setName]=useState(''),[address,setAddress]=useState(''),[port,setPort]=useState(8006),[tokenID,setTokenID]=useState(''),[secret,setSecret]=useState(''),[pin,setPin]=useState(''),[verified,setVerified]=useState(false),[busy,setBusy]=useState(false),[error,setError]=useState('')
 const [username,setUsername]=useState('root@pam'),[password,setPassword]=useState(''),[confirmed,setConfirmed]=useState(false)
 const resetPin=()=>{setPin('');setVerified(false);setConfirmed(false)}
 const observe=async()=>{setBusy(true);setError('');resetPin();try{const result=await api<{fingerprint:string}>('/api/proxmox/probe','POST',{address,port});setPin(result.fingerprint)}catch(e){setError(message(e))}finally{setBusy(false)}}
 const submit=async(e:FormEvent)=>{
  e.preventDefault();if(busy||!verified||(mode==='automatic'&&!confirmed))return
  setBusy(true);setError('')
  try{
   const host={name,address,port,fingerprint:pin,verified}
   if(mode==='automatic')await api('/api/proxmox/automatic','POST',{...host,username,password,confirmed})
   else await api('/api/proxmox','POST',{...host,token_id:tokenID,secret})
   saved(name,onboard)
  }catch(e){setError(message(e))}finally{setPassword('');setSecret('');setBusy(false)}
 }
 return <Modal title="Add Proxmox host" close={()=>{if(!busy)close()}}><form className="form" onSubmit={submit}>
 <label>Setup method<select disabled={busy} value={mode} onChange={e=>{setMode(e.target.value as 'automatic'|'manual');setPassword('');setSecret('');setConfirmed(false);setError('')}}><option value="automatic">Automatic setup (recommended)</option><option value="manual">Manual API token</option></select></label>
 <label>Name<input required disabled={busy} placeholder="proxmox-host" value={name} onChange={e=>setName(e.target.value)}/></label>
 <div className="field-pair"><label>Proxmox address<input required disabled={busy} placeholder="Hostname or IP" value={address} onChange={e=>{setAddress(e.target.value);resetPin()}}/></label>
 <label>HTTPS port<NumericInput min={1} max={65535} required disabled={busy} value={port||''} onChange={e=>{setPort(Number(e.target.value));resetPin()}}/></label></div>
 <label>SHA256 TLS certificate fingerprint<div className="inline-field"><input required disabled={busy} value={pin} onChange={e=>{setPin(e.target.value);setVerified(false);setConfirmed(false)}} placeholder="AA:BB:…"/><button type="button" className="secondary" disabled={!address||busy} onClick={observe}>Observe</button></div></label>
 <p className="muted small">Compare the fingerprint with your trusted Proxmox certificate details before connecting.</p>
 <label className="check"><input type="checkbox" required disabled={busy} checked={verified} onChange={e=>{setVerified(e.target.checked);setConfirmed(false)}}/>I independently verified this Proxmox certificate fingerprint.</label>
 {mode==='automatic'?<>
 <label>Proxmox username (including realm)<input required disabled={busy||!verified} placeholder="root@pam" autoComplete="off" value={username} onChange={e=>{setUsername(e.target.value);setConfirmed(false)}}/></label>
 <label>Proxmox password<input type="password" required disabled={busy||!verified} autoComplete="off" value={password} onChange={e=>{setPassword(e.target.value);setConfirmed(false)}}/></label>
 <p className="muted small">Used once, never saved. ProxBottom creates a dedicated user and token for inventory and power controls on currently discovered LXCs. New LXCs need additional power permissions. For two-factor authentication, use Manual API token.</p>
 {location.protocol==='http:'&&<p className="warning">This page uses HTTP. Your credentials will not be encrypted between your browser and ProxBottom. Use HTTPS where possible; only proceed on a trusted private network.</p>}
 <label className="check"><input type="checkbox" required disabled={busy||!verified} checked={confirmed} onChange={e=>setConfirmed(e.target.checked)}/>I authorize creation of a dedicated service user, API token and scoped roles on this Proxmox server.</label>
 </>:<>
 <label>API token ID<input required disabled={busy||!verified} placeholder="user@pve!proxbottom" value={tokenID} onChange={e=>setTokenID(e.target.value)}/></label>
 <label>API token secret<input type="password" required disabled={busy||!verified} autoComplete="off" value={secret} onChange={e=>setSecret(e.target.value)}/></label>
 <p className="muted small">Use a dedicated, scoped API token created in Proxmox.</p>
 {location.protocol==='http:'&&<p className="warning">This page uses HTTP. Your token will not be encrypted between your browser and ProxBottom. Use HTTPS where possible.</p>}
 </>}
 <label className="check"><input type="checkbox" disabled={busy} checked={onboard} onChange={e=>setOnboard(e.target.checked)}/>Set up Docker connections after discovery</label>
 {error&&<p className="error" role="alert">{error}</p>}
 <footer><button type="button" className="secondary" disabled={busy} onClick={close}>Cancel</button><button className="primary" disabled={!verified||busy||(mode==='automatic'&&!confirmed)}>{busy?'Connecting…':mode==='automatic'?'Set up and connect':'Connect and discover'}</button></footer>
 </form></Modal>
}

export function ProxmoxPanel({api,dockerHosts,openDocker,onboardDocker,dockerChanged,navigation,initialHost}:{navigation:ReactNode;initialHost?:string;api:Api;dockerHosts:Host[];openDocker:(name:string)=>void;onboardDocker:(name:string)=>void;dockerChanged:()=>void}){
 const [createNode,setCreateNode]=useState(''),[backup,setBackup]=useState<{node:string;vmid:number;name:string}|null>(null),[maintenance,setMaintenance]=useState<{host:string;action:Action}|null>(null)
 const [deleting,setDeleting]=useState<{node:string;lxc:LXC}|null>(null)
 const [taskWarning,setTaskWarning]=useState('')
 const [sortOrder,setSortOrder]=useState<LXCSort>('vmid-asc')
 const [links,setLinks]=useState<Link[]>([]),[linking,setLinking]=useState(false)
 const [hosts,setHosts]=useState<PVEHost[]>([]),[selected,setSelected]=useState(initialHost||''),[nodes,setNodes]=useState<Node[]>([]),[loading,setLoading]=useState(false),[error,setError]=useState(''),[add,setAdd]=useState(false),[remove,setRemove]=useState(false),[target,setTarget]=useState<Target|null>(null),[task,setTask]=useState<TaskState|null>(null),[busy,setBusy]=useState(false)
 const reloadHosts=useCallback(async()=>{try{const rows=await api<PVEHost[]>('/api/proxmox');setHosts(rows);setSelected(s=>rows.some(h=>h.name===s)?s:rows[0]?.name||'')}catch(e){setError(message(e))}},[api])
 const inventory=useCallback(async(name:string,signal?:AbortSignal)=>{if(!name)return;setLoading(true);setError('');try{const [rows,savedLinks]=await Promise.all([api<Node[]>(path(name)+'/inventory','GET',undefined,signal),api<Link[]>(path(name)+'/links','GET',undefined,signal)]);if(!signal?.aborted){setNodes(rows);setLinks(savedLinks)}}catch(e){if(!signal?.aborted)setError(message(e))}finally{if(!signal?.aborted)setLoading(false)}},[api])
 useEffect(()=>{void reloadHosts()},[reloadHosts])
 useEffect(()=>{setNodes([]);setTask(null);setTaskWarning('');if(!selected)return;const a=new AbortController();void inventory(selected,a.signal);return()=>a.abort()},[selected,inventory])
 useEffect(()=>{
  if(!task||task.status!=='Running')return
  const a=new AbortController()
  const timer=window.setInterval(async()=>{try{
   const status=await api<{status:string;exitstatus?:string}>(path(selected)+'/nodes/'+encodeURIComponent(task.node)+'/task?upid='+encodeURIComponent(task.upid),'GET',undefined,a.signal)
   if(status.status==='stopped'&&!a.signal.aborted){setTask(t=>t?{...t,status:status.exitstatus==='OK'?'Completed':status.exitstatus||'Finished — check Proxmox'}:null);void inventory(selected);dockerChanged()}
  }catch(e){if(!a.signal.aborted){setTask(t=>t?{...t,status:'Status unavailable — check Proxmox'}:null);setError(message(e))}}},3000)
  return()=>{a.abort();window.clearInterval(timer)}
 },[api,selected,task,inventory,dockerChanged])
 const act=async()=>{if(!target)return;setBusy(true);setError('');try{const data=await api<{upid:string}>(path(selected)+'/nodes/'+encodeURIComponent(target.node)+'/lxc/'+target.lxc.vmid+'/action','POST',{action:target.action,confirmed:true});setTask({node:target.node,upid:data.upid,target:verbs[target.action]+' '+target.lxc.vmid+' ('+target.lxc.name+')',status:'Running'});setTarget(null)}catch(e){setError(message(e))}finally{setBusy(false)}}
 const removeHost=async()=>{setBusy(true);setError('');try{await api(path(selected),'DELETE');setRemove(false);setNodes([]);setLinks([]);setSelected('');await reloadHosts()}catch(e){setError(message(e))}finally{setBusy(false)}}
 const link=async(node:string,vmid:number,ssh_host:string)=>{setLinking(true);setError('');try{await api(path(selected)+'/nodes/'+encodeURIComponent(node)+'/lxc/'+vmid+'/link','PUT',{ssh_host});setLinks(await api<Link[]>(path(selected)+'/links'))}catch(e){setError(message(e))}finally{setLinking(false)}}
 const taskRunning=task?.status==='Running'
 return <div className="workspace"><aside className="hosts">{navigation}<div className="rail-title"><h2>Proxmox</h2><button className="secondary small" onClick={()=>void inventory(selected)} disabled={!selected||loading}>↻ Refresh</button></div><nav aria-label="Proxmox hosts">{hosts.map(h=><button key={h.name} className={'host-link '+(selected===h.name?'selected':'')} disabled={taskRunning} onClick={()=>setSelected(h.name)}><span>{h.name}</span><small>{h.address}</small></button>)}</nav><button className="secondary pve-add" onClick={()=>setAdd(true)}>＋ Add Proxmox host</button></aside>
 <main className="main-content"><div className="main-heading"><div><h1>Proxmox LXCs</h1><p className="muted small">{selected||'Connect an independent Proxmox server'}</p></div>{selected&&<div className="heading-actions"><label className="lxc-sort"><span>Sort by</span><select aria-label="Sort LXCs" value={sortOrder} onChange={e=>setSortOrder(e.target.value as LXCSort)}><option value="vmid-asc">VMID (lowest first)</option><option value="vmid-desc">VMID (highest first)</option><option value="name-asc">Hostname (A–Z)</option><option value="name-desc">Hostname (Z–A)</option><option value="running-first">Running first</option></select></label><button className="text-button muted" disabled={taskRunning} onClick={()=>{setError('');setRemove(true)}}>Remove connection</button></div>}</div>
 {error&&!target&&!remove&&<p className="error" role="alert">{error}</p>}
 {!selected?<section className="empty"><h2>Add a Proxmox host</h2><p>Discover LXC containers over the Proxmox API.</p><button className="primary" onClick={()=>setAdd(true)}>Connect host</button></section>:loading?<p className="muted">Discovering LXCs…</p>:nodes.map(n=><article key={n.node} className="stack"><div className="stack-head"><div className="stack-title"><span><strong>{n.node}</strong><small>{n.status} · {n.lxcs.length} LXCs</small></span></div><button className="secondary" disabled={taskRunning||n.status!=='online'} onClick={()=>setCreateNode(n.node)}>＋ Create LXC</button></div>
 {n.lxcs.length===0?<p className="notice">No visible LXCs on this node.</p>:<div className="pve-lxc-list">{sortLXCs(n.lxcs,sortOrder).map(l=><div className="pve-lxc" key={l.vmid}><div><strong>{l.vmid} · {l.name}</strong><small className="muted">{l.status} · {l.cpus||'—'} CPU · {fmtMemory(l.mem||0)} / {fmtMemory(l.maxmem||0)} RAM</small><div className="pve-link"><label><span className="muted small">Docker connection</span><select aria-label={'Docker connection for LXC '+l.vmid} disabled={linking||taskRunning} value={links.find(z=>z.node===n.node&&z.vmid===l.vmid)?.ssh_host||''} onChange={e=>void link(n.node,l.vmid,e.target.value)}><option value="">Not linked</option>{dockerHosts.map(h=><option key={h.name} value={h.name}>{h.name} ({h.address})</option>)}</select></label>{links.find(z=>z.node===n.node&&z.vmid===l.vmid)&&<button className="secondary small" onClick={()=>openDocker(links.find(z=>z.node===n.node&&z.vmid===l.vmid)!.ssh_host)}>Manage Docker</button>}</div></div><div className="stack-actions"><button className="secondary" disabled={taskRunning} onClick={()=>setBackup({node:n.node,vmid:l.vmid,name:l.name})}>Backups</button>{l.status==='running'&&links.find(z=>z.node===n.node&&z.vmid===l.vmid)&&<select aria-label={'Maintenance for '+l.name} value="" disabled={taskRunning} onChange={e=>{if(e.target.value)setMaintenance({host:links.find(z=>z.node===n.node&&z.vmid===l.vmid)!.ssh_host,action:e.target.value as Action})}}><option value="">Maintenance</option><option value="os-update">Update OS</option><option value="install-tools">Install tools</option></select>}{l.status==='stopped'?<button className="primary" disabled={taskRunning} onClick={()=>{setError('');setTarget({node:n.node,lxc:l,action:'start'})}}>Start</button>:l.status==='running'?<><button className="secondary" disabled={taskRunning} onClick={()=>{setError('');setTarget({node:n.node,lxc:l,action:'reboot'})}}>Restart</button><button className="secondary" disabled={taskRunning} onClick={()=>{setError('');setTarget({node:n.node,lxc:l,action:'shutdown'})}}>Shut down</button></>:null}<button className="danger" title={l.status==='stopped'?'Permanently delete this LXC':'Shut down the LXC first'} disabled={taskRunning||linking||n.status!=='online'||l.status!=='stopped'} onClick={()=>setDeleting({node:n.node,lxc:l})}>Delete</button></div></div>)}</div>}</article>)}
 {task&&<section className="activity"><h2>Latest Proxmox task</h2><p>{task.target} · <strong>{task.status}</strong></p>{taskWarning&&<p className="warning">{taskWarning}</p>}<small className="muted">Proxmox records the task in its native task history.</small></section>}
 </main>
 {createNode&&<CreateLXCDialog api={api} base={path(selected)+'/nodes/'+encodeURIComponent(createNode)} node={createNode} automatic={/^proxbottom-[a-f0-9]{16}@pve!proxbottom$/.test(hosts.find(h=>h.name===selected)?.token_id||'')} close={()=>setCreateNode('')} submitted={r=>{setTaskWarning(r.warning||'');setTask({node:createNode,upid:r.upid,target:'Create LXC',status:r.setup_status?(r.setup_status==='complete'?'Completed':r.setup_status==='skipped'?'Created — setup skipped':'Check setup result'):'Running'});setCreateNode('');if(r.setup_id)void inventory(selected)}}/>}
 {deleting&&<DeleteLXCDialog api={api} base={path(selected)+'/nodes/'+encodeURIComponent(deleting.node)+'/lxc/'+deleting.lxc.vmid} node={deleting.node} vmid={deleting.lxc.vmid} hostname={deleting.lxc.name} linkedHost={links.find(z=>z.node===deleting.node&&z.vmid===deleting.lxc.vmid)?.ssh_host} close={()=>setDeleting(null)} submitted={r=>{setTaskWarning('');setTask({node:deleting.node,upid:r.upid,target:'Delete '+deleting.lxc.vmid+' ('+deleting.lxc.name+')',status:'Running'});setDeleting(null)}}/>}
 {backup&&<BackupDialog api={api} base={path(selected)+'/nodes/'+encodeURIComponent(backup.node)+'/lxc/'+backup.vmid} label={backup.vmid+' · '+backup.name} close={()=>setBackup(null)} submitted={r=>{setTaskWarning(r.warning||'');setTask({node:backup.node,upid:r.upid,target:'Backup '+backup.name,status:'Running'});setBackup(null)}}/>}
 {maintenance&&<OperationDialog api={api} host={maintenance.host} action={maintenance.action} close={()=>setMaintenance(null)} saved={()=>{openDocker(maintenance.host);setMaintenance(null)}}/>}
 {add&&<AddPVE api={api} close={()=>setAdd(false)} saved={(name,onboard)=>{setAdd(false);if(onboard)onboardDocker(name);else void reloadHosts()}}/>}
 {target&&<Modal title={verbs[target.action]+' LXC '+target.lxc.vmid+'?'} close={()=>setTarget(null)}><div className="form"><p>{verbs[target.action]} <strong>{target.lxc.name}</strong> on {target.node} via Proxmox. {target.action!=='start'?'This may interrupt every service inside the LXC.':''}</p>{error&&<p className="error" role="alert">{error}</p>}<footer><button className="secondary" onClick={()=>setTarget(null)} disabled={busy}>Cancel</button><button className="primary" onClick={act} disabled={busy}>{busy?'Submitting…':verbs[target.action]}</button></footer></div></Modal>}
 {remove&&<Modal title={'Remove '+selected+'?'} close={()=>{if(!busy)setRemove(false)}}><div className="form"><p>This removes the saved Proxmox connection, token and LXC links from ProxBottom. Existing Docker connections remain as standalone hosts. No actual LXC, VM or Proxmox configuration will change.</p><p className="muted small">To revoke the remote token, remove <code>{hosts.find(h=>h.name===selected)?.token_id}</code> and any dedicated service user and roles in Proxmox Permissions if they are no longer needed.</p>{error&&<p className="error" role="alert">{error}</p>}<footer><button className="secondary" onClick={()=>setRemove(false)} disabled={busy}>Cancel</button><button className="primary" onClick={removeHost} disabled={busy}>{busy?'Removing…':'Remove connection'}</button></footer></div></Modal>}
 </div>
}
