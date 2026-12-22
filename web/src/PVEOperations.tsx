import {NumericInput} from './NumericInput'
import {useEffect,useState,type FormEvent} from 'react'
import {Modal} from './Dialogs'
import {emptyTools,toolOperation,ToolChoices,type ToolSelection} from './Operations'
import {message,weekdays,type Api} from './api'
type Credentials={username:string;password:string}
type Result={upid:string;warning?:string;setup_id?:string;setup_status?:string}
type SetupStep={label:string;status:'pending'|'waiting'|'running'|'success'|'failed'|'skipped'|'warning'}
const stepStatus:Record<SetupStep['status'],{icon:string;label:string}>={pending:{icon:'○',label:'Pending'},waiting:{icon:'○',label:'Action needed'},running:{icon:'●',label:'In progress'},success:{icon:'✓',label:'Done'},failed:{icon:'×',label:'Failed'},skipped:{icon:'–',label:'Not run'},warning:{icon:'!',label:'Warning'}}
function SetupProgress({steps}:{steps:SetupStep[]}){
 const completed=steps.filter(s=>s.status==='success').length
 return <section className="setup-progress" aria-label="Setup progress"><div className="setup-progress-heading"><strong>Setup progress</strong><span className="muted small">{completed} of {steps.length} completed</span></div>
 <progress aria-label="Completed setup steps" value={completed} max={steps.length}/>
 <ol className="setup-steps">{steps.map(step=><li key={step.label} className={'setup-step step-'+step.status}><span className="setup-step-icon" aria-hidden="true">{stepStatus[step.status].icon}</span><span>{step.label}</span><small>{stepStatus[step.status].label}</small></li>)}</ol></section>
}
type SetupView={steps?:SetupStep[];status:string;stage?:string;error?:string;warning?:string;addresses:{address:string;interface:string}[]}
type Options={vmid:number;root_storage:string[];templates:{volid:string}[];bridges:string[]}
type BackupOptions={storage:string[];jobs:{id:string;storage:string;mode:string;schedule:string;enabled:number}[]}
function Auth({auth,setAuth,busy}:{auth:Credentials;setAuth:(v:Credentials)=>void;busy:boolean}){
 return <><p className="muted small">Use the saved API token if it has the required privileges, or enter a temporary Proxmox login. The login is not stored. Automatic setup tokens are intentionally scoped; creation, deletion and backup schedules typically require a temporary login.</p><div className="field-pair"><label>Proxmox username<input disabled={busy} placeholder="root@pam (optional)" value={auth.username} onChange={e=>setAuth({...auth,username:e.target.value})}/></label><label>Proxmox password<input disabled={busy} type="password" autoComplete="off" value={auth.password} onChange={e=>setAuth({...auth,password:e.target.value})}/></label></div>{location.protocol==='http:'&&<p className="warning">HTTP does not encrypt credentials between your browser and ProxBottom. Use a trusted private network or HTTPS.</p>}</>
}
export function CreateLXCDialog({api,base,node,automatic,close,submitted}:{api:Api;base:string;node:string;automatic:boolean;close:()=>void;submitted:(r:Result)=>void}){
 const [auth,setAuth]=useState<Credentials>({username:'root@pam',password:''}),[options,setOptions]=useState<Options|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState('')
 const [vmid,setID]=useState('100'),[hostname,setHostname]=useState(''),[tags,setTags]=useState(''),[template,setTemplate]=useState(''),[storage,setStorage]=useState(''),[disk,setDisk]=useState('8'),[cores,setCores]=useState('2'),[memory,setMemory]=useState('2048'),[swap,setSwap]=useState('512'),[bridge,setBridge]=useState(''),[ip,setIP]=useState('dhcp'),[gateway,setGateway]=useState(''),[mtu,setMTU]=useState('0'),[rootPassword,setRootPassword]=useState(''),[key,setKey]=useState(''),[unprivileged,setUnprivileged]=useState(true),[nesting,setNesting]=useState(true),[start,setStart]=useState(true),[onboot,setOnboot]=useState(true),[grant,setGrant]=useState(automatic)
 const [tools,setTools]=useState<ToolSelection>(emptyTools)
 const [rootSSH,setRootSSH]=useState(false)
 const [setup,setSetup]=useState<Result|null>(null),[setupView,setSetupView]=useState<SetupView|null>(null),[address,setAddress]=useState(''),[pin,setPin]=useState(''),[verified,setVerified]=useState(false),[pollError,setPollError]=useState('')
 // The prefilled account does not disable the existing API-token option.
 const requestAuth=auth.username==='root@pam'&&!auth.password?{username:'',password:''}:auth
 const selectedTools=tools.docker||tools.packages.length>0
 const needsSetup=selectedTools||rootSSH
 const needsNesting=tools.docker||tools.packages.includes('tailscale')
 const setupPath=setup?.setup_id?base+'/setup/'+encodeURIComponent(setup.setup_id):''
 useEffect(()=>{
  if(!setupPath)return
  const a=new AbortController()
  const refresh=async()=>{try{const v=await api<SetupView>(setupPath,'GET',undefined,a.signal);if(a.signal.aborted)return;setPollError('');setSetupView(old=>old?.status==='installing'&&v.status==='waiting'?old:v);if(v.status==='waiting')setAddress(old=>v.addresses.some(x=>x.address===old)?old:(v.addresses.find(x=>x.interface==='eth0'&&!x.address.includes(':'))?.address||v.addresses[0]?.address||''));}catch(e){if(!a.signal.aborted)setPollError(message(e))}}
  let timer:number|undefined
  const poll=async()=>{await refresh();if(!a.signal.aborted)timer=window.setTimeout(poll,2000)}
  void poll()
  return()=>{a.abort();window.clearTimeout(timer)}
 },[api,setupPath])
 useEffect(()=>{setPin('');setVerified(false)},[address])
 const observe=async()=>{setBusy(true);setError('');setPin('');setVerified(false);try{const r=await api<{fingerprint:string}>('/api/hosts/probe','POST',{address,port:22});setPin(r.fingerprint)}catch(e){setError(message(e))}finally{setBusy(false)}}
 const install=async()=>{setBusy(true);setError('');try{await api(setupPath,'POST',{address,fingerprint:pin,verified});setSetupView(v=>v?.status==='waiting'?{...v,status:'installing',stage:'Connecting to guest',steps:v.steps?.map(s=>s.status==='waiting'?{...s,status:'success'}:s.label==='Connecting to guest'?{...s,status:'running'}:s)}:v)}catch(e){setError(message(e))}finally{setBusy(false)}}
 const changeTools=(v:ToolSelection)=>{setTools(v);if(v.docker||v.packages.length)setStart(true);if(v.docker||v.packages.includes('tailscale'))setNesting(true)}
 const finish=async()=>{if(!setup)return;let v=setupView;if(v?.status==='waiting'){setBusy(true);try{v=await api<SetupView>(setupPath,'DELETE')}catch(e){setError(message(e));setBusy(false);return}}submitted({...setup,setup_status:pollError?'unavailable':v?.status||'waiting',warning:[setup.warning,v?.error,v?.warning,pollError?'Setup status unavailable. Check the guest before retrying.':undefined].filter(Boolean).join(' ')})}
 const load=async()=>{setBusy(true);setError('');try{const o=await api<Options>(base+'/create-options','POST',requestAuth);setOptions(o);setID(String(o.vmid));setTemplate(o.templates[0]?.volid||'');setStorage(o.root_storage[0]||'');setBridge(o.bridges[0]||'')}catch(e){setError(message(e))}finally{setBusy(false)}}
 const submit=async(e:FormEvent)=>{e.preventDefault();setBusy(true);setError('');try{const r=await api<Result>(base+'/lxc','POST',{...requestAuth,vmid:Number(vmid),hostname,tags,template,storage,disk:Number(disk),cores:Number(cores),memory:Number(memory),swap:Number(swap),bridge,ip,gateway,mtu:Number(mtu),root_password:rootPassword,allow_root_ssh_login:rootSSH,public_key:key,unprivileged,nesting,start,onboot,grant_power:grant,...(selectedTools?{tools:toolOperation(tools)}:{}),confirmed:true});setAuth({username:'',password:''});setRootPassword('');if(r.setup_id){setSetup(r);setBusy(false)}else submitted(r)}catch(e){setError(message(e));setBusy(false)}}
 if(setup){
  const state=setupView?.status||'creating',running=state==='creating'||state==='installing'
  const tail=tools.packages.includes('tailscale')
  return <Modal key="setup" title={'Set up '+hostname} close={()=>{if(!busy&&!running)void finish()}} wide><div className="form lifecycle-form">
  <p role="status"><strong>{setupView?.stage||'Creating LXC…'}</strong></p>
  {!!setupView?.steps?.length&&<SetupProgress steps={setupView.steps}/>}
  {state==='waiting'&&<><p>The LXC has been created. Verify its SSH identity once; ProxBottom will finish the requested setup using a temporary key without asking for another password.</p>
  <label>Guest IP<select value={address} onChange={e=>setAddress(e.target.value)} disabled={busy}><option value="">Waiting for guest network…</option>{setupView?.addresses.map(a=><option key={a.address} value={a.address}>{a.address} ({a.interface})</option>)}</select></label>
  <div className="inline-field"><button className="secondary" onClick={()=>void observe()} disabled={busy||!address}>Observe SSH fingerprint</button></div>
  {pin&&<><code className="path-list">{pin}</code><label className="check"><input type="checkbox" checked={verified} onChange={e=>setVerified(e.target.checked)} disabled={busy}/>I independently verified the new guest's SSH fingerprint.</label></>}
  <p className="muted small">Requires a Debian/Ubuntu template with OpenSSH already running and root key access. Your own login is preserved.</p></>}
  {state==='complete'&&<><p className="success">Guest setup completed.</p>{tail&&<><p>Tailscale is installed with your selected preferences. Sign in to your own tailnet when ready:</p><code className="path-list">{'tailscale up --ssh='+tools.tailscaleSSH+' --accept-dns='+tools.tailscaleDNS}</code></>}</>}
  {setupView?.error&&<p className="error" role="alert">{setupView.error}</p>}
  {setupView?.warning&&<p className="warning">{setupView.warning}</p>}
  {error&&<p className="error" role="alert">{error}</p>}{pollError&&<p className="warning" role="alert">Unable to refresh setup status: {pollError}. Check the guest before retrying.</p>}
  <footer>{state==='waiting'?<><button className="secondary" disabled={busy} onClick={()=>void finish()}>Skip remaining setup</button><button className="primary" disabled={busy||!verified||!pin||!address} onClick={()=>void install()}>{selectedTools?"Install selected tools":"Finish guest setup"}</button></>:<button className="primary" disabled={busy||(running&&!pollError)} onClick={()=>void finish()}>{running&&!pollError?'Working…':'Finish'}</button>}</footer>
  </div></Modal>
 }
 return <Modal key="create" title={'Create LXC · '+node} close={()=>{if(!busy)close()}} wide><form className="form lifecycle-form" onSubmit={submit}>
 <Auth auth={auth} setAuth={v=>{setAuth(v);setOptions(null)}} busy={busy}/>
 <p className="muted small">Leave the password blank with root@pam to use the saved API token.</p>
 <button type="button" className="secondary" disabled={busy} onClick={load}>{busy&&!options?'Loading…':options?'Reload node options':'Load node options'}</button>
 {options&&<><div className="field-pair"><label>VMID<NumericInput min={100} max={999999999} required value={vmid} onChange={e=>setID(e.target.value)}/></label><label>Hostname<input required pattern="[a-zA-Z0-9][a-zA-Z0-9-]*" value={hostname} onChange={e=>setHostname(e.target.value)}/></label></div>
 <label>Tags (optional)<input value={tags} onChange={e=>setTags(e.target.value)} placeholder="docker; homelab" maxLength={4096}/><span className="muted small">Separate tags with commas or semicolons.</span></label>
 <label>OS template<select required value={template} onChange={e=>setTemplate(e.target.value)}><option value="">Choose downloaded template</option>{options.templates.map(t=><option key={t.volid}>{t.volid}</option>)}</select></label>{!options.templates.length&&<p className="warning">No templates are visible. Try a temporary Proxmox login with storage access and reload first. If none are downloaded, download one in Proxmox.</p>}
 <div className="field-pair"><label>Root filesystem storage<select required value={storage} onChange={e=>setStorage(e.target.value)}><option value="">Choose storage</option>{options.root_storage.map(s=><option key={s}>{s}</option>)}</select></label><label>Disk (GiB)<NumericInput min={5} required value={disk} onChange={e=>setDisk(e.target.value)}/></label></div>
 <div className="field-pair"><label>CPU cores<NumericInput min={1} max={256} required value={cores} onChange={e=>setCores(e.target.value)}/></label><label>RAM (MiB)<NumericInput min={128} required value={memory} onChange={e=>setMemory(e.target.value)}/></label><label>Swap (MiB)<NumericInput min={0} required value={swap} onChange={e=>setSwap(e.target.value)}/></label></div>
 <div className="field-pair"><label>Network bridge<select required value={bridge} onChange={e=>setBridge(e.target.value)}><option value="">Choose bridge</option>{options.bridges.map(b=><option key={b}>{b}</option>)}</select></label><label>IPv4 address<input required placeholder="dhcp or 192.168.1.30/24" value={ip} onChange={e=>{setIP(e.target.value);if(e.target.value==='dhcp')setGateway('')}}/></label></div>
 <div className="field-pair"><label>Gateway<input disabled={ip==='dhcp'} value={gateway} onChange={e=>setGateway(e.target.value)}/></label><label>MTU (0 = default)<NumericInput min={0} max={65520} value={mtu} onChange={e=>setMTU(e.target.value)}/></label></div>
 <label>New LXC root password<input required={rootSSH} type="password" autoComplete="new-password" value={rootPassword} onChange={e=>setRootPassword(e.target.value)}/></label><label className="check"><input type="checkbox" checked={rootSSH} disabled={busy} onChange={e=>{setRootSSH(e.target.checked);if(e.target.checked)setStart(true)}}/>Allow root SSH password login</label>{rootSSH&&<p className="warning small">Requires the new LXC root password and a template with OpenSSH running and root key access. Only enable on a trusted network; use a strong password.</p>}<label>SSH public key (optional)<textarea rows={3} value={key} onChange={e=>setKey(e.target.value)}/></label>
 <label className="check"><input type="checkbox" checked={unprivileged} onChange={e=>setUnprivileged(e.target.checked)}/>Unprivileged LXC (recommended)</label><label className="check"><input type="checkbox" checked={nesting} disabled={needsNesting} onChange={e=>setNesting(e.target.checked)}/>Enable nesting for Docker</label><label className="check"><input type="checkbox" checked={start} disabled={needsSetup} onChange={e=>setStart(e.target.checked)}/>Start after creation</label><label className="check"><input type="checkbox" checked={onboot} onChange={e=>setOnboot(e.target.checked)}/>Start at host boot</label>{automatic&&<label className="check"><input type="checkbox" checked={grant} onChange={e=>setGrant(e.target.checked)}/>Grant the saved ProxBottom service account power access to this new LXC</label>}
 <h3>Tools to install (optional)</h3><ToolChoices value={tools} change={changeTools} busy={busy} creating/>
 <p className="muted small">{needsSetup?'The LXC starts after creation. ProxBottom uses a temporary SSH key to complete the requested setup after you verify the guest fingerprint. Choose a Debian/Ubuntu template with SSH and root key access.':'After creation, connect to the guest over SSH in Docker to manage Compose stacks.'} Proxmox API creation does not overwrite an existing guest.</p></>}
 {error&&<p className="error" role="alert">{error}</p>}<footer><button type="button" className="secondary" onClick={close} disabled={busy}>Cancel</button><button className="primary" disabled={busy||!options||!template||!storage||!bridge||(!rootPassword&&!key)||(rootSSH&&!rootPassword)}>{busy?'Submitting…':'Create LXC'}</button></footer></form></Modal>
}
export function BackupDialog({api,base,label,close,submitted}:{api:Api;base:string;label:string;close:()=>void;submitted:(r:Result)=>void}){
 const [auth,setAuth]=useState<Credentials>({username:'',password:''}),[options,setOptions]=useState<BackupOptions|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState(''),[notice,setNotice]=useState('')
 const [storage,setStorage]=useState(''),[mode,setMode]=useState('snapshot'),[schedule,setSchedule]=useState(false),[frequency,setFrequency]=useState('daily'),[days,setDays]=useState<number[]>([1]),[time,setTime]=useState('02:00'),[deleting,setDeleting]=useState('')
 const load=async()=>{setBusy(true);setError('');try{const o=await api<BackupOptions>(base+'/backup-options','POST',auth);setOptions(o);setStorage(s=>o.storage.includes(s)?s:o.storage[0]||'')}catch(e){setError(message(e))}finally{setBusy(false)}}
 const run=async(action:string,job_id='')=>{setBusy(true);setError('');setNotice('');try{const r=await api<Result>(base+'/backup','POST',{...auth,action,storage,mode,days:frequency==='daily'?[]:days,time,job_id,confirmed:true});if(action==='run'){submitted(r);return}setDeleting('');setNotice(action==='delete'?'Backup schedule removed; previous backups remain.':'Native Proxmox backup schedule created.');await load()}catch(e){setError(message(e))}finally{setBusy(false)}}
 return <Modal title={'Backups · '+label} close={()=>{if(!busy)close()}} wide><form className="form lifecycle-form" onSubmit={e=>{e.preventDefault();void run(schedule?'schedule':'run')}}><Auth auth={auth} setAuth={v=>{setAuth(v);setOptions(null)}} busy={busy}/><button type="button" disabled={busy} className="secondary" onClick={load}>Load backup options</button>
 {options&&<><label>Backup storage<select required value={storage} onChange={e=>setStorage(e.target.value)}><option value="">Choose backup storage</option>{options.storage.map(s=><option key={s}>{s}</option>)}</select></label><label>Backup mode<select value={mode} onChange={e=>setMode(e.target.value)}><option value="snapshot">Snapshot (recommended)</option><option value="suspend">Suspend</option><option value="stop">Stop guest</option></select></label><label className="check"><input type="checkbox" checked={schedule} onChange={e=>setSchedule(e.target.checked)}/>Create recurring backup schedule</label>
 {schedule&&<><div className="field-pair"><label>Frequency<select value={frequency} onChange={e=>{setFrequency(e.target.value);setDays([1])}}><option value="daily">Daily</option><option value="weekly">Weekly</option><option value="specific">Specific days</option></select></label><label>Time (Proxmox server timezone)<input type="time" value={time} required onChange={e=>setTime(e.target.value)}/></label></div>{frequency==='weekly'?<label>Day<select value={days[0]} onChange={e=>setDays([+e.target.value])}>{weekdays.map((d,i)=><option key={d} value={i}>{d}</option>)}</select></label>:frequency==='specific'?<div className="bulk-settings">{weekdays.map((d,i)=><label className="check" key={d}><input type="checkbox" checked={days.includes(i)} onChange={e=>setDays(old=>e.target.checked?[...old,i]:old.filter(x=>x!==i))}/>{d}</label>)}</div>:null}<p className="muted small">Runs in Proxmox even when ProxBottom is offline. Proxmox storage retention settings still apply.</p></>}
 <p className="warning">Backups use storage space. Suspend or stop mode can interrupt services.</p>
 <h3>ProxBottom backup schedules</h3>{options.jobs.length===0?<p className="muted small">No schedules created by ProxBottom for this guest.</p>:options.jobs.map(j=><div className="inline-field" key={j.id}><span>{j.storage} · {j.schedule} · {j.mode}{!j.enabled?' · disabled':''}</span>{deleting===j.id?<><button type="button" className="secondary" disabled={busy} onClick={()=>setDeleting('')}>Cancel</button><button type="button" className="primary" disabled={busy} onClick={()=>void run('delete',j.id)}>Confirm removal</button></>:<button type="button" className="secondary" disabled={busy} onClick={()=>setDeleting(j.id)}>Remove schedule</button>}</div>)}</>}
 {notice&&<p className="success">{notice}</p>}{error&&<p className="error" role="alert">{error}</p>}<footer><button className="secondary" type="button" disabled={busy} onClick={close}>Close</button><button className="primary" disabled={busy||!options||!storage||(schedule&&frequency!=='daily'&&!days.length)}>{busy?'Working…':schedule?'Create schedule':'Run backup'}</button></footer></form></Modal>
}

export function DeleteLXCDialog({api,base,node,vmid,hostname,linkedHost,openDocker,close,submitted}:{api:Api;base:string;node:string;vmid:number;hostname:string;linkedHost?:string;openDocker:(name:string)=>void;close:()=>void;submitted:(r:Result)=>void}){
 const [auth,setAuth]=useState<Credentials>({username:'root@pam',password:''}),[confirmation,setConfirmation]=useState(''),[busy,setBusy]=useState(false),[error,setError]=useState('')
 const submit=async(e:FormEvent)=>{
  e.preventDefault();if(busy||linkedHost||confirmation!==String(vmid))return
  setBusy(true);setError('')
  const requestAuth=auth.username==='root@pam'&&!auth.password?{username:'',password:''}:auth
  try{const r=await api<Result>(base+'/delete','POST',{...requestAuth,hostname,confirm_vmid:confirmation});submitted(r)}catch(e){setError(message(e))}finally{setBusy(false);setAuth(a=>({...a,password:''}))}
 }
 return <Modal title={'Delete LXC '+vmid+'?'} close={()=>{if(!busy)close()}}><form className="form lifecycle-form" onSubmit={submit}>
 <p>Delete <strong>{hostname}</strong> (VMID {vmid}) on <strong>{node}</strong> permanently.</p>
 <p className="warning">This destroys the LXC, its configuration and its owned disks. It cannot be undone. Existing backup archives are not deleted; review any Proxmox backup schedules or other references to this VMID before reusing it.</p>
 {linkedHost?<><p className="warning">This guest has a saved Docker connection ({linkedHost}). Remove that connection in Docker first so its credentials and update schedules cannot target a future guest.</p><footer><button type="button" className="secondary" onClick={close}>Cancel</button><button type="button" className="primary" onClick={()=>{close();openDocker(linkedHost)}}>Manage Docker connection</button></footer></>:<>
 <Auth auth={auth} setAuth={setAuth} busy={busy}/>
 <p className="muted small">Leave the password blank with root@pam to use the saved API token.</p>
 <label>Type {vmid} to confirm<input value={confirmation} onChange={e=>setConfirmation(e.target.value)} inputMode="numeric" autoComplete="off" required disabled={busy} placeholder={String(vmid)}/></label>
 {error&&<p className="error" role="alert">{error}</p>}
 <footer><button type="button" className="secondary" onClick={close} disabled={busy}>Cancel</button><button className="danger" disabled={busy||confirmation!==String(vmid)}>{busy?'Submitting…':'Delete LXC'}</button></footer>
 </>}
 </form></Modal>
}
