import type {Host,Job,Schedule} from './api'
import {formatTime,formatSchedule} from './api'
import {Activity} from './Activity'
import type {Group} from './DiscoveredHosts'
import {useState} from 'react'

export type View='dashboard'|'proxmox'|'docker'
const sections:{value:View;label:string;symbol:string}[]=[
 {value:'dashboard',label:'Dashboard',symbol:'▦'},
 {value:'proxmox',label:'Proxmox',symbol:'▤'},
 {value:'docker',label:'Docker',symbol:'▣'},
]
export function Navigation({view,change}:{view:View;change:(view:View)=>void}){
 return <nav className="app-navigation" aria-label="Main navigation">{sections.map(s=><button key={s.value} className={'app-nav-link '+(s.value===view?'selected':'')} aria-current={view===s.value?'page':undefined} onClick={()=>change(s.value)}><span className="nav-symbol" aria-hidden="true">{s.symbol}</span>{s.label}</button>)}</nav>
}

function Metric({label,value,detail}:{label:string;value:number|string;detail:string}){
 return <div className="dashboard-metric"><span className="muted small">{label}</span><strong>{value}</strong><span className="muted small">{detail}</span></div>
}

type DashboardProps={groups:Group[];hosts:Host[];jobs:Job[];schedules:Schedule[];discoveryLoading:boolean;discoveryReady:boolean;discoveryError:string;hostsReady:boolean;activityReady:boolean;hostError:string;activityError:string;refresh:()=>Promise<void>;openProxmox:(host?:string)=>void;openDocker:(host?:string)=>void}
export function Dashboard({groups,hosts,jobs,schedules,discoveryLoading,discoveryReady,discoveryError,hostsReady,activityReady,hostError,activityError,refresh,openProxmox,openDocker}:DashboardProps){
 const [refreshing,setRefreshing]=useState(false)
 const guests=groups.flatMap(g=>g.guests)
 const running=guests.filter(g=>g.status==='running').length
 const stopped=guests.filter(g=>g.status==='stopped').length
 const unavailable=groups.filter(g=>g.error).length
 const pveReady=discoveryReady&&!discoveryError
 const jobsActive=jobs.filter(j=>j.status==='running'||j.status==='queued').length
 const upcoming=[...schedules].sort((a,b)=>a.next_at-b.next_at)
 const linked=new Set(guests.map(g=>g.dockerHost).filter(Boolean))
 const doRefresh=async()=>{setRefreshing(true);try{await refresh()}finally{setRefreshing(false)}}
 return <main className="main-content dashboard-content">
  <div className="main-heading"><div><h1>Dashboard</h1><p className="muted small">Your homelab at a glance</p></div><button className="secondary" disabled={refreshing||discoveryLoading} onClick={()=>void doRefresh()}>{refreshing||discoveryLoading?'Refreshing…':'↻ Refresh'}</button></div>
  {discoveryError&&<p className="error" role="alert">Proxmox inventory unavailable: {discoveryError}</p>}
  {hostError&&<p className="error" role="alert">Docker hosts unavailable: {hostError}</p>}
  {activityError&&<p className="error" role="alert">Activity and schedules unavailable: {activityError}</p>}
  <div className="dashboard-metrics">
   <Metric label="Proxmox hosts" value={pveReady?groups.length:'—'} detail={pveReady?(unavailable?`${unavailable} inventory unavailable`:'Configured connections'):discoveryError?'Inventory unavailable':'Loading inventory'}/>
   <Metric label={unavailable?'Visible LXCs':'LXCs'} value={pveReady?guests.length:'—'} detail={pveReady?`${running} running · ${stopped} stopped${guests.length-running-stopped?` · ${guests.length-running-stopped} other`:''}`:discoveryError?'Inventory unavailable':'Waiting for inventory'}/>
   <Metric label="Docker hosts" value={hostsReady&&!hostError?hosts.length:'—'} detail={hostsReady&&!hostError?'Configured SSH connections':hostError?'Host list unavailable':'Waiting for host list'}/>
   <Metric label="Scheduled updates" value={activityReady&&!activityError?schedules.length:'—'} detail={activityReady&&!activityError?`${jobsActive} operation${jobsActive===1?'':'s'} queued or running`:activityError?'Schedules unavailable':'Waiting for schedules'}/>
  </div>
  <div className="dashboard-hosts">
   <section className="stack dashboard-panel"><div className="dashboard-panel-heading"><h2>Proxmox</h2><button className="text-button dashboard-link" onClick={()=>openProxmox()}>Manage Proxmox →</button></div>
    {!pveReady?<p className="muted small">{discoveryError?'Try refreshing the inventory.':'Discovering Proxmox hosts…'}</p>:groups.length===0?<div className="dashboard-empty"><p className="muted">No Proxmox hosts configured.</p><button className="secondary" onClick={()=>openProxmox()}>Connect a host</button></div>:<ul className="dashboard-list">{groups.map(g=>{const active=g.guests.filter(l=>l.status==='running').length;return <li key={g.name}><button className="dashboard-row" onClick={()=>openProxmox(g.name)}><div><strong>{g.name}</strong><small className="muted">{g.error?'Inventory unavailable':`${g.guests.length} LXC${g.guests.length===1?'':'s'}`}</small></div><span className={'state '+(g.error?'attention':'good')}>{g.error?'Unavailable':`${active} running`}</span><span className="dashboard-arrow" aria-hidden="true">›</span></button></li>})}</ul>}
   </section>
   <section className="stack dashboard-panel"><div className="dashboard-panel-heading"><h2>Docker</h2><button className="text-button dashboard-link" onClick={()=>openDocker()}>Manage Docker →</button></div>
    {!hostsReady||hostError?<p className="muted small">{hostError?'Try refreshing the host list.':'Loading Docker hosts…'}</p>:hosts.length===0?<div className="dashboard-empty"><p className="muted">No Docker connections configured.</p><button className="secondary" onClick={()=>openDocker()}>Connect a host</button></div>:<ul className="dashboard-list">{[...hosts].sort((a,b)=>a.name.localeCompare(b.name,undefined,{numeric:true})).map(h=><li key={h.name}><button className="dashboard-row" onClick={()=>openDocker(h.name)}><div><strong>{h.name}</strong><small className="muted">{h.address}:{h.port}</small></div>{linked.has(h.name)&&<span className="muted small">Linked LXC</span>}<span className="dashboard-arrow" aria-hidden="true">›</span></button></li>)}</ul>}
   </section>
  </div>
  <section className="stack dashboard-panel"><div className="dashboard-panel-heading"><h2>Upcoming updates</h2></div>{!activityReady||activityError?<p className="muted small">Schedule data unavailable.</p>:upcoming.length===0?<p className="muted small">No updates scheduled.</p>:<div className="container-table dashboard-schedules"><table><thead><tr><th>Stack</th><th>Schedule</th><th>Next update</th></tr></thead><tbody>{upcoming.map(s=><tr key={JSON.stringify([s.host,s.project])}><td><button className="text-button dashboard-link" onClick={()=>openDocker(s.host)}>{s.host} / {s.project}</button></td><td>{formatSchedule(s)}</td><td>{formatTime(s.next_at,s.timezone||undefined)}{s.timezone&&<small className="muted dashboard-timezone">{s.timezone}</small>}</td></tr>)}</tbody></table></div>}</section>
  <Activity jobs={jobs.slice(0,10)} title="Recent activity" emptyMessage={!activityReady||activityError?'Activity data unavailable.':'No operations yet.'}/>
 </main>
}
