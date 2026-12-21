import {useEffect,useState} from 'react'
import {Modal} from './Dialogs'
import {guestPath,type Guest} from './DiscoveredHosts'
import {message,type Api,type Host,type Inventory} from './api'

type Address={interface:string;address:string}
type Row={guest:Guest;addresses:Address[];address:string;selected:boolean;name:string;fingerprint:string;verified:boolean;status:string;loading:boolean;success?:boolean}
type Network='lan'|'tailscale'
const namePattern=/^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$/
function suggestedAddress(addresses:Address[], network:Network){
 const candidates=addresses.filter(a=>network==='tailscale'?a.interface==='tailscale0':a.interface!=='tailscale0')
 // Never guess between multiple interfaces/addresses. Prefer a unique IPv4
 // address when a dual-stack guest has both; the operator can choose IPv6.
 const ipv4=candidates.filter(a=>!a.address.includes(':'))
 return ipv4.length===1?ipv4[0].address:candidates.length===1?candidates[0].address:''
}
function initialRows(guests:Guest[],hosts:Host[]):Row[]{
 const used=new Set(hosts.map(h=>h.name))
 return guests.map(guest=>{
  let name=guest.name
  if(!namePattern.test(name)||used.has(name)){
   const base=guest.server.slice(0,39)+'-'+guest.vmid
   name=base;let i=2;while(used.has(name))name=base+'-'+i++
  }
  used.add(name)
  return {guest,addresses:[],address:'',selected:false,name,fingerprint:'',verified:false,status:'Looking up addresses…',loading:true}
 })
}
export function BulkConnect({api,guests,hosts,close,completed}:{api:Api;guests:Guest[];hosts:Host[];close:()=>void;completed:(firstConnected:string)=>void}){
 const [rows,setRows]=useState(()=>initialRows(guests,hosts))
 const [network,setNetwork]=useState<Network>('lan'),[username,setUsername]=useState('root'),[port,setPort]=useState(22),[password,setPassword]=useState('')
 const [phase,setPhase]=useState<'choose'|'review'|'done'>('choose'),[busy,setBusy]=useState(false)
 const patch=(key:string,values:Partial<Row>)=>setRows(old=>old.map(r=>r.guest.key===key?{...r,...values}:r))
 // Bounded groups avoid a sudden burst of requests to a small Proxmox host.
 useEffect(()=>{
  const ctrl=new AbortController()
  const discover=async()=>{
   const targets=guests.slice()
   for(let i=0;i<targets.length&&!ctrl.signal.aborted;i+=4){
    await Promise.all(targets.slice(i,i+4).map(async guest=>{
     try{const addresses=await api<Address[]>(guestPath(guest)+'/addresses','GET',undefined,ctrl.signal);if(ctrl.signal.aborted)return;const address=suggestedAddress(addresses,'lan');patch(guest.key,{addresses,address,selected:!!address&&!hosts.some(h=>h.address===address&&h.port===22),status:addresses.length?'':'No live IP — connect individually',loading:false})}
     catch(e){if(!ctrl.signal.aborted)patch(guest.key,{status:message(e),loading:false})}
    }))
   }
  }
  void discover();return()=>ctrl.abort()
  // Only the initial guest snapshot is used; the server revalidates each target.
 },[]) // eslint-disable-line react-hooks/exhaustive-deps
 const loading=rows.some(r=>r.loading)
 const alreadyEnrolled=(r:Row)=>hosts.some(h=>h.address===r.address&&h.port===port)
 const selected=rows.filter(r=>r.selected&&r.address&&!alreadyEnrolled(r))
 const duplicated=(r:Row)=>selected.some(x=>x.guest.key!==r.guest.key&&x.address===r.address)
 const eligible=selected.filter(r=>!alreadyEnrolled(r)&&!duplicated(r))
 const validPort=Number.isInteger(port)&&port>=1&&port<=65535
 const verified=rows.filter(r=>r.selected&&r.verified&&r.fingerprint)
 const changeNetwork=(next:Network)=>{setNetwork(next);setRows(old=>old.map(r=>{const address=suggestedAddress(r.addresses,next);return {...r,address,selected:!!address&&!hosts.some(h=>h.address===address&&h.port===port),fingerprint:'',verified:false}}))}
 const observe=async()=>{
  if(!eligible.length||busy||!validPort||!namePattern.test(username))return
  setBusy(true);setPhase('review')
  setRows(old=>old.map(r=>({...r,selected:eligible.some(x=>x.guest.key===r.guest.key),fingerprint:'',verified:false,status:r.selected&&!eligible.some(x=>x.guest.key===r.guest.key)?'Skipped — duplicate or existing connection':eligible.some(x=>x.guest.key===r.guest.key)?'Observing SSH identity…':r.status})))
  try{
   for(let i=0;i<eligible.length;i+=4)await Promise.all(eligible.slice(i,i+4).map(async r=>{
    try{const result=await api<{fingerprint:string}>('/api/hosts/probe','POST',{address:r.address,port});patch(r.guest.key,{fingerprint:result.fingerprint,status:'Verify fingerprint'})}
    catch(e){patch(r.guest.key,{status:message(e),selected:false})}
   }))
  }finally{setBusy(false)}
 }
 const connect=async()=>{
  if(!password||!verified.length||busy)return
  setBusy(true)
  // One attempt per explicitly verified guest. No background credential trials.
  const targets=verified.slice(),secret=password
  let firstConnected=''
  setPassword('');setPhase('done')
  setRows(old=>old.map(r=>({...r,status:targets.some(x=>x.guest.key===r.guest.key)?'Waiting…':r.fingerprint?'Skipped — not verified':r.status})))
  try{
   for(const r of targets){
    patch(r.guest.key,{status:'Connecting and discovering Docker…'})
    try{
     const inv=await api<Inventory>(guestPath(r.guest)+'/connect-docker','POST',{name:r.name,address:r.address,port,username,auth:'password',fingerprint:r.fingerprint,verified:true,password:secret})
     if(!firstConnected)firstConnected=r.name
     patch(r.guest.key,{status:`Connected · ${inv.stacks.length} Compose stack${inv.stacks.length===1?'':'s'}`,success:true})
    }catch(e){patch(r.guest.key,{status:message(e),success:false})}
   }
  }finally{setBusy(false);completed(firstConnected)}
 }
 return <Modal wide title="Connect discovered LXCs" close={()=>{if(!busy)close()}}><div className="form bulk-connect">
 {phase==='choose'?<><p className="muted">Choose LXCs that use the same SSH login. Existing Docker connections stay unchanged.</p>
 <div className="bulk-settings"><label>Preferred network<select disabled={loading||busy} value={network} onChange={e=>changeNetwork(e.target.value as Network)}><option value="lan">LAN / other network</option><option value="tailscale">Tailscale</option></select></label><label>SSH username<input disabled={busy} value={username} onChange={e=>setUsername(e.target.value)} autoComplete="off"/></label><label>SSH port<input type="number" min={1} max={65535} disabled={busy} value={port} onChange={e=>setPort(Number(e.target.value))}/></label></div>
 <div className="bulk-toolbar"><strong>{selected.length} selected</strong><button className="secondary small" disabled={loading||busy} onClick={()=>setRows(old=>old.map(r=>({...r,selected:!!r.address&&!alreadyEnrolled(r)})))}>Select available</button><button className="secondary small" disabled={busy} onClick={()=>setRows(old=>old.map(r=>({...r,selected:false})))}>Clear</button></div>
 <div className="bulk-list">{rows.map(r=><article className="bulk-row" key={r.guest.key}><label className="check"><input type="checkbox" aria-label={'Select '+r.guest.name+' on '+r.guest.server+' '+r.guest.vmid} checked={r.selected&&!alreadyEnrolled(r)} disabled={busy||!r.address||alreadyEnrolled(r)} onChange={e=>patch(r.guest.key,{selected:e.target.checked})}/><span><strong>{r.guest.name}</strong><small>{r.guest.server} · {r.guest.node} · LXC {r.guest.vmid}</small></span></label><label>SSH address<select aria-label={'SSH address for '+r.guest.name+' on '+r.guest.server+' '+r.guest.vmid} value={r.address} disabled={busy||r.loading||!r.addresses.length} onChange={e=>patch(r.guest.key,{address:e.target.value,selected:!!e.target.value&&!hosts.some(h=>h.address===e.target.value&&h.port===port),fingerprint:'',verified:false})}><option value="">Choose address</option>{r.addresses.map(a=><option value={a.address} key={a.address}>{a.address} ({a.interface})</option>)}</select></label><small className="muted">{alreadyEnrolled(r)?'Already enrolled — link individually':duplicated(r)?'Duplicate address — select just one':r.status}</small></article>)}</div>
 <footer><button className="secondary" onClick={close}>Cancel</button><button className="primary" disabled={loading||busy||!eligible.length||!validPort||!namePattern.test(username)} onClick={()=>void observe()}>Review SSH identities ({eligible.length})</button></footer></>:<>
 <p className="muted">{phase==='review'?'Independently compare each SSH fingerprint with its trusted host key. Only verified LXCs will receive the shared password.':'Connection results. Failed or skipped LXCs remain available for individual setup or another bulk connection.'}</p>
 {phase==='review'&&<div className="bulk-toolbar"><strong>{verified.length} verified</strong><button className="secondary small" disabled={busy||!rows.some(r=>r.fingerprint)} onClick={()=>setRows(old=>old.map(r=>({...r,verified:!!r.fingerprint&&r.selected})))}>I verified all displayed fingerprints</button><button className="secondary small" disabled={busy} onClick={()=>setRows(old=>old.map(r=>({...r,verified:false})))}>Clear verification</button></div>}
 <div className="bulk-list">{rows.filter(r=>r.selected||r.fingerprint||r.success!==undefined||r.status).map(r=><article className="bulk-row bulk-review" key={r.guest.key}><label className="check">{phase==='review'&&<input type="checkbox" checked={r.verified} disabled={busy||!r.fingerprint||!r.selected} onChange={e=>patch(r.guest.key,{verified:e.target.checked})} aria-label={'Verify '+r.guest.name+' on '+r.guest.server+' '+r.guest.vmid}/> }<span><strong>{r.guest.name}</strong><small>{r.guest.server} · LXC {r.guest.vmid} · {r.address||'No address'}</small></span></label>{phase==='review'&&r.fingerprint&&<code>{r.fingerprint}</code>}<small className={r.success?'bulk-ok':'muted'}>{r.status}</small></article>)}</div>
 {phase==='review'?<><label>Shared SSH password<input type="password" autoComplete="off" value={password} disabled={busy} onChange={e=>setPassword(e.target.value)}/></label>{location.protocol==='http:'&&<p className="warning">This page uses HTTP. Passwords are not encrypted between your browser and ProxBottom; use HTTPS where possible.</p>}<p className="muted small">Only successful connections are saved, with encrypted credentials. Nothing is installed, restarted, or updated.</p><footer><button className="secondary" disabled={busy} onClick={()=>{setPhase('choose');setPassword('');setRows(old=>old.map(r=>({...r,fingerprint:'',verified:false})))}}>Back</button><button className="primary" disabled={busy||!verified.length||!password} onClick={()=>void connect()}>Connect {verified.length} LXC{verified.length===1?'':'s'}</button></footer></>:<footer><button className="primary" disabled={busy} onClick={close}>{busy?'Connecting…':'Done'}</button></footer>}
 </>}
 </div></Modal>
}
