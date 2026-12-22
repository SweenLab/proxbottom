import {NumericInput} from './NumericInput'
import { useEffect, useRef, useState, type ReactNode, type FormEvent } from 'react'
import { type Api,type Host,type Stack,type Schedule,type CalendarMode,weekdays,hostPath,projectPath,message } from './api'

export function Modal({title,close,children,wide=false}:{title:string;close:()=>void;children:ReactNode;wide?:boolean}){
 const ref=useRef<HTMLDialogElement>(null)
 useEffect(()=>{ref.current?.showModal()},[])
 return <dialog ref={ref} onCancel={e=>{e.preventDefault();close()}} className={wide?'modal modal-wide':'modal'}><header><h2>{title}</h2><button className="icon-button" onClick={close} aria-label="Close dialog">×</button></header>{children}</dialog>
}
function Feedback({error}:{error:string}){return error?<p role="alert" className="error">{error}</p>:null}
export function AddHost({api,close,added,initialName='',addressLookup}:{api:Api;close:()=>void;added:(host:Host,key:string)=>void;initialName?:string;addressLookup?:string}){
 const [name,setName]=useState(initialName),[address,setAddress]=useState(''),[port,setPort]=useState(22),[username,setUsername]=useState('root')
 const [auth,setAuth]=useState<Host['auth']>('password'),[password,setPassword]=useState(''),[fingerprint,setFingerprint]=useState(''),[verified,setVerified]=useState(false)
 const [busy,setBusy]=useState(false),[error,setError]=useState(''),[observed,setObserved]=useState('')
 const [addresses,setAddresses]=useState<{interface:string;address:string}[]>([]),[addressLoading,setAddressLoading]=useState(!!addressLookup)
 useEffect(()=>{
  if(!addressLookup)return
  const ctrl=new AbortController()
  api<{interface:string;address:string}[]>(addressLookup,'GET',undefined,ctrl.signal).then(rows=>{
   if(ctrl.signal.aborted)return
   setAddresses(rows)
   if(rows.length===1)setAddress(old=>old||rows[0].address)
  }).catch(()=>{}).finally(()=>{if(!ctrl.signal.aborted)setAddressLoading(false)})
  return()=>ctrl.abort()
 },[api,addressLookup])
 const resetPin=()=>{setFingerprint('');setVerified(false);setObserved('')}
 const probe=async()=>{setBusy(true);setError('');try{const result=await api<{fingerprint:string;key_type:string}>('/api/hosts/probe','POST',{address,port});setFingerprint(result.fingerprint);setObserved(result.key_type);setVerified(false)}catch(e){setError(message(e))}finally{setBusy(false)}}
 const submit=async(e:FormEvent)=>{e.preventDefault();setBusy(true);setError('');const host:Host={name,address,port,username,auth,fingerprint};try{const result=await api<{public_key:string}>('/api/hosts','POST',{...host,password:auth==='password'?password:'',verified});setPassword('');added(host,result.public_key)}catch(e){setError(message(e))}finally{setBusy(false)}}
 return <Modal title={addressLookup?"Connect Docker to LXC":"Add host"} close={()=>{if(!busy)close()}}><form onSubmit={submit} className="form">
  <label>Host name<input required autoFocus value={name} onChange={e=>setName(e.target.value)} placeholder="docker-host" pattern="[A-Za-z0-9][A-Za-z0-9_.-]{0,62}"/></label>
  <div className="field-pair"><label>SSH address<input required value={address} onChange={e=>{setAddress(e.target.value);resetPin()}} placeholder="Host name or IP"/></label><label>Port<NumericInput required min="1" max="65535" value={port||''} onChange={e=>{setPort(Number(e.target.value));resetPin()}}/></label></div>
  {addressLookup&&(addressLoading?<p className="muted small">Looking up LXC addresses…</p>:addresses.length>0?<label>Discovered addresses<select value={addresses.some(a=>a.address===address)?address:''} onChange={e=>{if(e.target.value){setAddress(e.target.value);resetPin()}}}><option value="">Choose an IP or enter your own</option>{addresses.map(a=><option key={a.address} value={a.address}>{a.address} ({a.interface})</option>)}</select></label>:<p className="muted small">No live address reported; enter the LXC address manually.</p>)}
  <label>SSH username<input required value={username} onChange={e=>setUsername(e.target.value)} autoComplete="off"/></label>
  <label>Authentication<select value={auth} onChange={e=>{setAuth(e.target.value as Host['auth']);setPassword('')}}><option value="password">Password</option><option value="key">Generate SSH key</option></select></label>
  {auth==='password'&&<label>SSH password<input required type="password" value={password} onChange={e=>setPassword(e.target.value)} autoComplete="new-password"/></label>}
  <label>Host fingerprint<div className="inline-field"><input required value={fingerprint} onChange={e=>{setFingerprint(e.target.value);setVerified(false);setObserved('')}} placeholder="SHA256:…"/><button type="button" className="secondary" disabled={!address||busy} onClick={probe}>Observe</button></div></label>
  {observed&&<p className="muted small">Observed {observed} key. Compare this fingerprint with the trusted server console before accepting it.</p>}
  <label className="check"><input type="checkbox" checked={verified} onChange={e=>setVerified(e.target.checked)} required/>I have independently verified this SSH host fingerprint.</label>
  <Feedback error={error}/><footer><button type="button" className="secondary" onClick={close}>Cancel</button><button className="primary" disabled={busy||!verified}>{busy?'Working…':'Add host'}</button></footer>
 </form></Modal>
}
const lines=(x:string)=>x.split('\n').map(x=>x.trim()).filter(Boolean)
export function Configure({api,host,stack,close,saved}:{api:Api;host:string;stack?:Stack;close:()=>void;saved:()=>void}){
 const c=stack?.context
 const [project,setProject]=useState(stack?.project||''),[dir,setDir]=useState(c?.working_dir||''),[files,setFiles]=useState(c?.config_files.join('\n')||''),[env,setEnv]=useState(c?.env_files?.join('\n')||''),[profiles,setProfiles]=useState(c?.profiles?.join('\n')||'')
 const [confirmed,setConfirmed]=useState(false),[busy,setBusy]=useState(false),[error,setError]=useState('')
 const submit=async(e:FormEvent)=>{e.preventDefault();setBusy(true);setError('');try{await api(projectPath(host,project)+'/context','PUT',{working_dir:dir,config_files:lines(files),env_files:lines(env),profiles:lines(profiles),env_context_known:confirmed});saved()}catch(e){setError(message(e))}finally{setBusy(false)}}
 return <Modal title={stack?'Configure '+stack.project:'Register Compose stack'} close={close}><form onSubmit={submit} className="form">
 <label>Compose project name<input required value={project} readOnly={!!stack} onChange={e=>{setProject(e.target.value);setConfirmed(false)}} pattern="[a-z0-9][a-z0-9_-]*"/></label>
 <label>Working directory<input required value={dir} onChange={e=>{setDir(e.target.value);setConfirmed(false)}} placeholder="/opt/my-stack"/></label>
 <label>Compose file paths (one per line, in order)<textarea required rows={3} value={files} onChange={e=>{setFiles(e.target.value);setConfirmed(false)}} placeholder="/opt/my-stack/docker-compose.yml"/></label>
 <label>Custom environment files (optional)<textarea rows={2} value={env} onChange={e=>{setEnv(e.target.value);setConfirmed(false)}} placeholder="Leave empty for Compose's default .env behavior"/></label>
 <label>Active Compose profiles (optional)<textarea rows={2} value={profiles} onChange={e=>{setProfiles(e.target.value);setConfirmed(false)}} placeholder="One profile per line"/></label>
 <label className="check"><input type="checkbox" required checked={confirmed} onChange={e=>setConfirmed(e.target.checked)}/>These are the original Compose settings; no additional shell variables or flags are needed.</label>
 <p className="muted small">Changing this configuration disables its existing schedule until you enable it again. Updates may recreate or start services in this project.</p>
 <Feedback error={error}/><footer><button type="button" className="secondary" onClick={close}>Cancel</button><button className="primary" disabled={busy||!confirmed}>{busy?'Saving…':'Save configuration'}</button></footer>
 </form></Modal>
}
export function UpdateDialog({api,host,stack,close,saved}:{api:Api;host:string;stack:Stack;close:()=>void;saved:()=>void}){
 const [busy,setBusy]=useState(false),[error,setError]=useState('')
 const run=async()=>{setBusy(true);try{await api(projectPath(host,stack.project)+'/update','POST',{confirmed:true});saved()}catch(e){setError(message(e));setBusy(false)}}
 return <Modal title={'Update '+stack.project+'?'} close={close}><div className="form"><p>ProxBottom will run <code>docker compose pull</code> and <code>docker compose up -d</code> using the saved configuration on <strong>{host}</strong>.</p>
 <div className="path-list">{stack.context?.config_files.map(f=><code key={f}>{f}</code>)}</div>
 <p className="warning">Services may restart or start if stopped. An update can cause downtime, and a failed apply can require manual recovery. ProxBottom will not delete volumes or prune images.</p>
 <Feedback error={error}/><footer><button className="secondary" onClick={close} disabled={busy}>Cancel</button><button className="primary" onClick={run} disabled={busy}>{busy?'Queueing…':'Pull & update'}</button></footer></div></Modal>
}
export function ScheduleDialog({api,host,stack,schedule,close,saved}:{api:Api;host:string;stack:Stack;schedule?:Schedule;close:()=>void;saved:()=>void}){
 const [mode,setMode]=useState<CalendarMode>(schedule&&schedule.mode!=='interval'?schedule.mode:'daily')
 const [enabled,setEnabled]=useState(!!schedule),[confirmed,setConfirmed]=useState(false),[error,setError]=useState(''),[busy,setBusy]=useState(false)
 const [timezone,setTimezone]=useState('')
 const [weeklyDay,setWeeklyDay]=useState(schedule?.mode==='weekly'?schedule.weekdays[0]:1)
 const [weeklyTime,setWeeklyTime]=useState(schedule?.mode==='weekly'?schedule.times[0]:'03:00')
 const [days,setDays]=useState<number[]>(schedule?.mode==='specific'?schedule.weekdays:[])
 const [times,setTimes]=useState<string[]>(schedule?.mode==='daily'||schedule?.mode==='specific'?[...schedule.times]:['03:00'])
 useEffect(()=>{const controller=new AbortController();api<{timezone:string}>('/api/schedule-timezone','GET',undefined,controller.signal).then(v=>setTimezone(v.timezone)).catch(e=>{if(!controller.signal.aborted)setError(message(e))});return()=>controller.abort()},[api])
 const duplicateTimes=mode!=='weekly'&&new Set(times).size!==times.length
 const invalid=mode==='weekly'?!weeklyTime:!times.length||times.some(t=>!t)||duplicateTimes||(mode==='specific'&&!days.length)
 const submit=async(e:FormEvent)=>{e.preventDefault();if(enabled&&(!confirmed||invalid||!timezone))return;setBusy(true);setError('');try{await api(projectPath(host,stack.project)+'/schedule','PUT',{enabled,mode,weekdays:mode==='weekly'?[weeklyDay]:mode==='specific'?days:[],times:mode==='weekly'?[weeklyTime]:times,confirmed});saved()}catch(e){setError(message(e));setBusy(false)}}
 return <Modal title={'Schedule '+stack.project} close={close}><form className="form" onSubmit={submit}>
 <label className="check"><input type="checkbox" checked={enabled} onChange={e=>{setEnabled(e.target.checked);setConfirmed(false)}}/>Enable automatic updates</label>
 {enabled&&<>
 {schedule?.mode==='interval'&&<p className="warning">Current schedule: every {schedule.interval_hours} hours. Saving replaces it; cancel to keep it.</p>}
 {schedule?.timezone&&timezone&&schedule.timezone!==timezone&&<p className="warning">Current schedule uses {schedule.timezone}. Saving will use {timezone}.</p>}
 <label>Frequency<select value={mode} onChange={e=>{setMode(e.target.value as CalendarMode);setConfirmed(false)}}><option value="daily">Daily</option><option value="weekly">Weekly</option><option value="specific">Specific days</option></select></label>
 {mode==='weekly'?<><label>Day of the week<select value={weeklyDay} onChange={e=>{setWeeklyDay(Number(e.target.value));setConfirmed(false)}}>{weekdays.map((day,i)=><option key={day} value={i}>{day}</option>)}</select></label><label>Update time<input type="time" step={60} required value={weeklyTime} onChange={e=>{setWeeklyTime(e.target.value);setConfirmed(false)}}/></label></>:<>
 {mode==='specific'&&<fieldset className="schedule-fieldset"><legend>Days of the week</legend><div className="schedule-days">{weekdays.map((day,i)=><button className="secondary" type="button" key={day} aria-label={day} aria-pressed={days.includes(i)} onClick={()=>{setDays(old=>old.includes(i)?old.filter(d=>d!==i):[...old,i]);setConfirmed(false)}}>{day.slice(0,3)}</button>)}</div></fieldset>}
 <fieldset className="schedule-fieldset"><legend>Update times</legend>{mode==='specific'&&<p className="muted small">These times apply on every selected day.</p>}
 {times.map((time,i)=><div className="schedule-time" key={i}><input aria-label={'Update time '+(i+1)} type="time" step={60} required value={time} onChange={e=>{setTimes(old=>old.map((t,j)=>j===i?e.target.value:t));setConfirmed(false)}}/>{times.length>1&&<button className="secondary" type="button" aria-label={'Remove time '+(i+1)} onClick={()=>{setTimes(old=>old.filter((_,j)=>j!==i));setConfirmed(false)}}>×</button>}</div>)}
 <button className="secondary schedule-add-time" type="button" disabled={times.length>=1440} onClick={()=>{setTimes(old=>[...old,'']);setConfirmed(false)}}>＋ Add time</button>
 {duplicateTimes&&<p className="error" role="alert">Choose different update times.</p>}</fieldset></>}
 <p className="muted small">Timezone: {timezone||'Loading…'}. ProxBottom must be running.</p>
 <label className="check"><input type="checkbox" checked={confirmed} required onChange={e=>setConfirmed(e.target.checked)}/>I authorize unattended pulls and updates for this stack, including possible service interruptions.</label></>}
 <Feedback error={error}/><footer><button className="secondary" type="button" onClick={close}>Cancel</button><button className="primary" disabled={busy||(enabled&&(!confirmed||invalid||!timezone))}>{busy?'Saving…':'Save schedule'}</button></footer></form></Modal>
}
export function PublicKeyDialog({api,host,initial,close}:{api:Api;host:string;initial:string;close:()=>void}){
 const [key,setKey]=useState(initial),[error,setError]=useState(''),[copied,setCopied]=useState(false)
 useEffect(()=>{if(!initial)api<{public_key:string}>(hostPath(host)+'/public-key').then(x=>setKey(x.public_key)).catch(e=>setError(message(e)))},[initial,host,api])
 return <Modal title={'SSH key · '+host} close={close}><div className="form"><p>Add this public key to the approved SSH account's authorized keys. ProxBottom will never change the remote host's SSH settings.</p><textarea readOnly rows={4} value={key}/><Feedback error={error}/><footer><button className="secondary" onClick={()=>navigator.clipboard.writeText(key).then(()=>setCopied(true)).catch(()=>setError('Copy the key manually.'))} disabled={!key}>{copied?'Copied':'Copy key'}</button><button className="primary" onClick={close}>Done</button></footer></div></Modal>
}
