import {useState,type FormEvent} from 'react'
import {Modal} from './Dialogs'
import {hostPath,message,type Api} from './api'

export const actionLabels={up:'Up',down:'Down',start:'Start',stop:'Stop',restart:'Restart','os-update':'Update OS','install-tools':'Install tools'} as const
export type Action=keyof typeof actionLabels
export const toolNames=['curl','wget','git','nano','jq','unzip','ping','ssh','sudo','python','tailscale']
export type ToolSelection={packages:string[];docker:boolean;tailscaleSSH:boolean;tailscaleDNS:boolean}
export const emptyTools:ToolSelection={packages:[],docker:false,tailscaleSSH:false,tailscaleDNS:true}
export function toolOperation(t:ToolSelection){return {action:'install-tools',packages:t.packages,docker:t.docker,...(t.packages.includes('tailscale')?{tailscale_ssh:t.tailscaleSSH,tailscale_accept_dns:t.tailscaleDNS}:{})}}
export function ToolChoices({value,change,busy,creating=false}:{value:ToolSelection;change:(v:ToolSelection)=>void;busy:boolean;creating?:boolean}){
 const tailscale=value.packages.includes('tailscale')
 return <><div className="bulk-settings">{toolNames.map(p=><label key={p} className="check"><input type="checkbox" checked={value.packages.includes(p)} onChange={e=>change({...value,packages:e.target.checked?[...value.packages,p]:value.packages.filter(x=>x!==p)})} disabled={busy}/>{p==='tailscale'?'Tailscale':p==='ssh'?'OpenSSH server':p==='python'?'Python 3':p}</label>)}</div>
 <label className="check"><input type="checkbox" checked={value.docker} onChange={e=>change({...value,docker:e.target.checked})} disabled={busy}/>Docker Engine and Compose</label>
 {tailscale&&<><div className="field-pair"><label>Tailscale SSH<select value={String(value.tailscaleSSH)} onChange={e=>change({...value,tailscaleSSH:e.target.value==='true'})} disabled={busy}><option value="false">False</option><option value="true">True</option></select></label><label>Accept Tailscale DNS<select value={String(value.tailscaleDNS)} onChange={e=>change({...value,tailscaleDNS:e.target.value==='true'})} disabled={busy}><option value="true">True</option><option value="false">False</option></select></label></div><p className="muted small">{creating?'TUN passthrough (/dev/net/tun) and nesting are configured automatically.':'This existing LXC must already have TUN access.'} Tailnet sign-in is separate.</p></>}
 </>
}
export function OperationDialog({api,host,project,action,close,saved}:{api:Api;host:string;project?:string;action:Action;close:()=>void;saved:()=>void}){
 const [busy,setBusy]=useState(false),[error,setError]=useState(''),[tools,setTools]=useState<ToolSelection>(emptyTools)
 const run=async(e:FormEvent)=>{e.preventDefault();setBusy(true);setError('');try{await api(hostPath(host)+'/operations','POST',{project:project||'',...(action==='install-tools'?toolOperation(tools):{action}),confirmed:true});saved()}catch(e){setError(message(e));setBusy(false)}}
 const maintenance=action==='os-update'||action==='install-tools'
 return <Modal title={actionLabels[action]+' · '+(project||host)} close={()=>{if(!busy)close()}}><form className="form" onSubmit={run}>
 <p>{maintenance?'Runs on '+host+' over SSH. Requires a Debian or Ubuntu guest and root SSH access. Disable automatic stack updates before maintenance.':'Run docker compose '+action+' using the saved configuration on '+host+'.'}</p>
 {action==='install-tools'&&<><ToolChoices value={tools} change={setTools} busy={busy}/><p className="muted small">Uses signed apt repositories. Docker needs a compatible LXC configuration including nesting.</p></>}
 <p className="warning">{action==='down'?'Stops and removes stack containers and networks. Named volumes are preserved; anonymous volumes may not be reattached.':maintenance?'Packages and services may change or restart. OS updates do not reboot the guest.':'This may interrupt or start services.'}</p>
 {error&&<p role="alert" className="error">{error}</p>}<footer><button type="button" className="secondary" onClick={close} disabled={busy}>Cancel</button><button className="primary" disabled={busy||(action==='install-tools'&&!tools.docker&&!tools.packages.length)}>{busy?'Queueing…':actionLabels[action]}</button></footer></form></Modal>
}
export function CreateStack({api,host,close,saved}:{api:Api;host:string;close:()=>void;saved:()=>void}){
 const [project,setProject]=useState(''),[dir,setDir]=useState(''),[compose,setCompose]=useState(''),[env,setEnv]=useState(''),[withEnv,setWithEnv]=useState(false),[busy,setBusy]=useState(false),[error,setError]=useState('')
 const submit=async(e:FormEvent)=>{e.preventDefault();setBusy(true);setError('');try{await api(hostPath(host)+'/projects','POST',{project,directory:dir,compose,env,with_env:withEnv,confirmed:true});saved()}catch(e){setError(message(e));setBusy(false)}}
 return <Modal title="Create Compose stack" close={()=>{if(!busy)close()}} wide><form className="form" onSubmit={submit}><label>Project name<input required pattern="[a-z0-9][a-z0-9_-]*" value={project} onChange={e=>setProject(e.target.value)}/></label><label>New project directory<input required placeholder="/opt/my-app" value={dir} onChange={e=>setDir(e.target.value)}/></label><label>compose.yaml<textarea className="file-content" rows={12} required spellCheck={false} value={compose} onChange={e=>setCompose(e.target.value)} /></label><label className="check"><input type="checkbox" checked={withEnv} onChange={e=>setWithEnv(e.target.checked)}/>Create .env</label>{withEnv&&<label>.env<textarea rows={6} spellCheck={false} value={env} onChange={e=>setEnv(e.target.value)}/></label>}<p className="muted small">Parent directory must already exist. Files are created privately without overwriting anything. Use Up or Update stack after reviewing configuration.</p>{error&&<p className="error" role="alert">{error}</p>}<footer><button type="button" className="secondary" onClick={close} disabled={busy}>Cancel</button><button className="primary" disabled={busy}>{busy?'Creating…':'Create stack'}</button></footer></form></Modal>
}
