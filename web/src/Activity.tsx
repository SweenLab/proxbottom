import { useState } from 'react'
import { formatTime, type Job } from './api'

function duration(start:number,end:number|null){
 const seconds=Math.max(0,Math.floor((end??Date.now()/1000)-start))
 const minutes=Math.floor(seconds/60)
 return minutes?minutes+'m '+seconds%60+'s':seconds+'s'
}

function ActivityRow({job}:{job:Job}){
 const [expanded,setExpanded]=useState(false)
 const steps=job.steps??[]
 const detailId='activity-details-'+job.id
 return <>
 <tr>
  <td><button className="activity-disclosure" aria-expanded={expanded} aria-controls={detailId} aria-label={`${expanded?'Hide':'Show'} activity details for ${job.host} / ${job.project}, job ${job.id}`} onClick={()=>setExpanded(value=>!value)}><span className={'chevron '+(expanded?'expanded':'')} aria-hidden="true">›</span>{formatTime(job.created_at)}</button></td>
  <td>{job.host} / {job.project==='@host'?'Maintenance':job.project}</td>
  <td><span className={'job-status '+job.status}>{job.status}</span></td>
  <td>{job.trigger} · {job.message||'Waiting for worker'}</td>
 </tr>
 <tr className="activity-detail" id={detailId} hidden={!expanded}><td colSpan={4}>
  <div className="activity-detail-panel">
   <div className="activity-timing muted small">
    {job.started_at!=null&&<span>Started {formatTime(job.started_at)}</span>}
    {job.finished_at!=null&&<span>Finished {formatTime(job.finished_at)}</span>}
    {job.started_at!=null&&<span>Duration: {duration(job.started_at,job.finished_at)}</span>}
   </div>
   {steps.length>0?<ol className="activity-steps">{steps.map((step,index)=><li className="activity-step" key={index}>
    <span className={'job-status '+step.status}>{step.status}</span>
    <div className="step-main"><span>{step.label}</span>{step.command&&<code>{step.command}</code>}</div>
    <span className="step-time muted small">{duration(step.started_at,step.finished_at)}</span>
   </li>)}</ol>:<p className="muted small">{job.status==='queued'?'Waiting for worker.':job.status==='running'?'Waiting for the first stage.':'Detailed stages were not recorded for this earlier operation.'}</p>}
  </div>
 </td></tr>
 </>
}
export function Activity({jobs,title='Activity',emptyMessage='No operations yet.'}:{jobs:Job[];title?:string;emptyMessage?:string}){
 return <section className="activity"><h2>{title}</h2>{jobs.length===0?<p className="muted small">{emptyMessage}</p>:<div className="activity-scroll"><table><thead><tr><th>Time</th><th>Stack</th><th>Status</th><th>Event</th></tr></thead><tbody>{jobs.map(job=><ActivityRow key={job.id} job={job}/>)}</tbody></table></div>}</section>
}
