import {useCallback,useEffect,useRef,useState} from 'react'
import {message,type Api,type Host} from './api'

type PVEHost={name:string}
type Node={node:string;status:string;lxcs:{vmid:number;name:string;status:string}[]}
type Link={node:string;vmid:number;ssh_host:string}
export type Guest={key:string;server:string;node:string;vmid:number;name:string;status:string;dockerHost?:string}
export type Group={name:string;guests:Guest[];error?:string}
export const guestPath=(g:Guest)=>'/api/proxmox/'+encodeURIComponent(g.server)+'/nodes/'+encodeURIComponent(g.node)+'/lxc/'+g.vmid

// Discovery is a derived view, not a second set of stored Docker hosts.
// A Proxmox server + node + guest ID uniquely identifies every imported LXC.
export function useDiscoveredHosts(api:Api,enabled:boolean){
 const [groups,setGroups]=useState<Group[]>([]),[loading,setLoading]=useState(false),[error,setError]=useState(''),[ready,setReady]=useState(false)
 const active=useRef<AbortController|null>(null)
 const refresh=useCallback(async()=>{
  active.current?.abort()
  const ctrl=new AbortController();active.current=ctrl
  setLoading(true);setError('')
  try{
   const hosts=await api<PVEHost[]>('/api/proxmox','GET',undefined,ctrl.signal)
   const results=await Promise.all(hosts.map(async(h):Promise<Group>=>{
    try{
     const path='/api/proxmox/'+encodeURIComponent(h.name)
     const [nodes,links]=await Promise.all([api<Node[]>(path+'/inventory','GET',undefined,ctrl.signal),api<Link[]>(path+'/links','GET',undefined,ctrl.signal)])
     const guests=nodes.flatMap(node=>node.lxcs.map(l=>({key:JSON.stringify([h.name,node.node,l.vmid]),server:h.name,node:node.node,vmid:l.vmid,name:l.name||String(l.vmid),status:l.status,dockerHost:links.find(z=>z.node===node.node&&z.vmid===l.vmid)?.ssh_host})))
     guests.sort((a,b)=>a.vmid-b.vmid||a.node.localeCompare(b.node))
     return {name:h.name,guests}
    }catch(e){return {name:h.name,guests:[],error:message(e)}}
   }))
   if(!ctrl.signal.aborted)setGroups(results)
  }catch(e){if(!ctrl.signal.aborted){setError(message(e));setGroups([])}}
  finally{if(!ctrl.signal.aborted){setLoading(false);setReady(true)}}
 },[api])
 useEffect(()=>{
  if(enabled)void refresh()
  else{active.current?.abort();setLoading(false);setGroups([]);setError('');setReady(false)}
  return()=>active.current?.abort()
 },[enabled,refresh])
 return {groups,loading,error,refresh,ready}
}

export function DockerHosts({hosts,groups,selected,pending,chooseHost,chooseGuest}:{hosts:Host[];groups:Group[];selected:string;pending:string;chooseHost:(name:string)=>void;chooseGuest:(guest:Guest)=>void}){
 const connected=new Set(groups.flatMap(g=>g.guests.map(l=>l.dockerHost).filter(Boolean)))
 const standalone=hosts.filter(h=>!connected.has(h.name))
 return <nav className="docker-host-groups" aria-label="Docker hosts">
 {groups.map(group=><section key={group.name} className="docker-host-group"><h3>{group.name}</h3><div className="docker-host-list">
 {group.guests.map(g=>{
  const host=hosts.find(h=>h.name===g.dockerHost)
  const active=host?selected===host.name:pending===g.key
  return <button key={g.key} className={'host-link '+(active?'selected':'')} onClick={()=>host?chooseHost(host.name):chooseGuest(g)}><span>{g.name}</span><small>LXC {g.vmid} · {host?'Docker configured':'Not connected'}</small></button>
 })}
 {group.error?<p className="muted small no-hosts" title={group.error}>Discovery unavailable</p>:group.guests.length===0?<p className="muted small no-hosts">No visible LXCs</p>:null}
 </div></section>)}
 {standalone.length>0&&<section className="docker-host-group">{groups.length>0&&<h3>Standalone hosts</h3>}<div className="docker-host-list">{standalone.map(h=><button key={h.name} className={'host-link '+(h.name===selected?'selected':'')} onClick={()=>chooseHost(h.name)}><span>{h.name}</span><small>{h.address}</small></button>)}</div></section>}
 </nav>
}

export function GuestConnection({guest,hosts,connect,link,busy}:{guest:Guest;hosts:Host[];connect:()=>void;link:(name:string)=>void;busy:boolean}){
 const [choice,setChoice]=useState('')
 return <section className="stack guest-connection"><h2 className="section-heading">Connect Docker</h2>
 <p className="muted">Discovered through Proxmox. {guest.status==='stopped'?'Start this LXC in the Proxmox tab before connecting Docker.':'Connect to the LXC to manage its Compose stacks.'} Docker installation has not been verified.</p>
 <button className="primary" disabled={busy||guest.status==='stopped'} onClick={connect}>Connect to Docker</button>
 {hosts.length>0&&<div className="guest-existing"><h3>Already connected?</h3><label>Existing Docker host<select value={choice} disabled={busy} onChange={e=>setChoice(e.target.value)}><option value="">Select Docker host</option>{hosts.map(h=><option key={h.name} value={h.name}>{h.name} ({h.address})</option>)}</select></label><button className="secondary" disabled={busy||!hosts.some(h=>h.name===choice)} onClick={()=>link(choice)}>Link existing host</button></div>}
 </section>
}
