export type Host = {name:string;address:string;port:number;username:string;fingerprint:string;auth:'key'|'password'}
export type ComposeContext = {source?:string;working_dir:string;config_files:string[];env_files?:string[];env_context_known:boolean;profiles?:string[]}
export type Container = {id:string;name:string;image:string;state:string;health?:string;service?:string;ports?:Record<string,{HostIp:string;HostPort:string}[]|null>}
export type Stack = {project:string;containers:Container[];context?:ComposeContext;warning?:string}
export type Inventory = {host:string;stacks:Stack[];standalone:Container[];discovered_at:string}
export type JobStep = {label:string;command?:string;status:string;started_at:number;finished_at:number|null}
export type Job = {id:number;host:string;project:string;trigger:string;status:string;message:string;created_at:number;started_at:number|null;finished_at:number|null;steps?:JobStep[]}
export type CalendarMode = 'daily'|'weekly'|'specific'
export type Schedule = {host:string;project:string;mode:CalendarMode|'interval';interval_hours?:number;next_at:number;weekdays:number[];times:string[];timezone:string}
export const weekdays=['Sunday','Monday','Tuesday','Wednesday','Thursday','Friday','Saturday']
export function formatSchedule(schedule:Schedule){
  if(schedule.mode==='interval')return 'Every '+schedule.interval_hours+'h (legacy)'
  const days=schedule.mode==='daily'?'Daily':schedule.mode==='weekly'?'Weekly · '+weekdays[schedule.weekdays[0]]:schedule.weekdays.map(d=>weekdays[d].slice(0,3)).join(', ')
  const times=schedule.times.map(t=>{const [h,m]=t.split(':').map(Number);return (h%12||12)+':'+String(m).padStart(2,'0')+(h<12?' AM':' PM')})
  return days+' · '+(times.length>4?times.length+' times':times.join(', '))
}
export type Api = <T>(path:string,method?:string,body?:unknown,signal?:AbortSignal)=>Promise<T>
export const hostPath=(name:string)=>'/api/hosts/'+encodeURIComponent(name)
export const projectPath=(host:string,project:string)=>hostPath(host)+'/projects/'+encodeURIComponent(project)
export async function request<T>(path:string,token:string,method='GET',body?:unknown,signal?:AbortSignal):Promise<T>{
  const response=await fetch(path,{method,signal,cache:'no-store',headers:{...(token?{Authorization:'Bearer '+token}:{}),...(body!==undefined?{'Content-Type':'application/json'}:{})},body:body!==undefined?JSON.stringify(body):undefined})
  const data=await response.json().catch(()=>null)
  if(!response.ok)throw new Error(data?.error||'Request failed ('+response.status+')')
  return data as T
}
export function message(error:unknown){return error instanceof Error?error.message:'Something went wrong'}
export const formatTime=(seconds:number,timezone?:string)=>new Date(seconds*1000).toLocaleString(undefined,{dateStyle:'medium',timeStyle:'short',timeZone:timezone})
