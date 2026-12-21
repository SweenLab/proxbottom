import {useEffect,useState,type FormEvent} from 'react'
import {Modal} from './Dialogs'
import {type Api,type Stack,projectPath,message} from './api'

type FileChoice={path:string;kind:string}
type FileData={path:string;content:string;revision:string}
type FileList={files:FileChoice[];working_dir:string}
type Saved={backup_path:string;revision:string}

const maxBytes=256*1024
const normalize=(text:string)=>text.replace(/\r\n?/g,'\n')

export function FileEditor({api,host,stack,close,scheduleActive}:{api:Api;host:string;stack:Stack;close:()=>void;scheduleActive:boolean}){
 const base=projectPath(host,stack.project)
 const [list,setList]=useState<FileList|null>(null),[file,setFile]=useState<FileData|null>(null)
 const [requested,setRequested]=useState(''),[custom,setCustom]=useState(''),[draft,setDraft]=useState('')
 const [creating,setCreating]=useState(false),[newPath,setNewPath]=useState(''),[newContent,setNewContent]=useState('')
 const [busy,setBusy]=useState(false),[loading,setLoading]=useState(true),[error,setError]=useState(''),[saved,setSaved]=useState('')
 const dirty=!!file&&draft!==normalize(file.content)
 const bytes=new TextEncoder().encode(draft).length
 const discard=()=>!dirty||window.confirm('Discard unsaved changes?')
 const closeEditor=()=>{if(!busy&&discard())close()}
 const openFile=async(path:string)=>{
  if(!path||busy||!discard())return
  setBusy(true);setError('');setSaved('')
  try{
   const next=await api<FileData>(base+'/file?path='+encodeURIComponent(path))
   setFile(next);setRequested(path);setDraft(normalize(next.content))
  }catch(e){setError(message(e))}finally{setBusy(false)}
 }
 useEffect(()=>{
  const ctrl=new AbortController()
  async function load(){
   try{
    const choices=await api<FileList>(base+'/files','GET',undefined,ctrl.signal)
    if(ctrl.signal.aborted)return
    setList(choices)
    if(choices.files.length){
     const path=choices.files[0].path
     const next=await api<FileData>(base+'/file?path='+encodeURIComponent(path),'GET',undefined,ctrl.signal)
     if(!ctrl.signal.aborted){setFile(next);setRequested(path);setDraft(normalize(next.content))}
    }
   }catch(e){if(!ctrl.signal.aborted)setError(message(e))}
   finally{if(!ctrl.signal.aborted)setLoading(false)}
  }
  void load();return()=>ctrl.abort()
 },[api,base])
 useEffect(()=>{
  if(!dirty)return
  const warn=(e:BeforeUnloadEvent)=>{e.preventDefault();e.returnValue=''}
  window.addEventListener('beforeunload',warn)
  return()=>window.removeEventListener('beforeunload',warn)
 },[dirty])
 const save=async()=>{
  if(!file||!dirty||busy||scheduleActive||bytes>maxBytes)return
  const crlf=file.content.includes('\r\n')&&!file.content.replace(/\r\n/g,'').includes('\n')&&!file.content.replace(/\r\n/g,'').includes('\r')
  const bareCR=file.content.includes('\r')&&!file.content.includes('\n')
  const content=crlf?draft.replace(/\n/g,'\r\n'):bareCR?draft.replace(/\n/g,'\r'):draft
  if(new TextEncoder().encode(content).length>maxBytes){setError('File exceeds 256 KiB.');return}
  const mixed=file.content.includes('\r')&&!crlf&&!bareCR
  if(!window.confirm('Save changes to '+file.path+'? A private backup will be made. No deployment will run.'+(mixed?' Mixed line endings will be normalized to LF.':'')))return
  setBusy(true);setError('');setSaved('')
  try{
   const result=await api<Saved>(base+'/file','PUT',{path:requested,content,revision:file.revision,confirmed:true})
   setFile({...file,content,revision:result.revision});setSaved(result.backup_path)
  }catch(e){setError(message(e))}finally{setBusy(false)}
 }
 const create=async(e:FormEvent)=>{e.preventDefault();if(busy||scheduleActive||!newPath.trim())return;setBusy(true);setError('');try{await api(base+'/file','POST',{path:newPath.trim(),content:newContent,confirmed:true});setCreating(false);setNewContent('');const next=await api<FileData>(base+'/file?path='+encodeURIComponent(newPath.trim()));setFile(next);setRequested(newPath.trim());setDraft(normalize(next.content));setSaved('')}catch(e){setError(message(e))}finally{setBusy(false)}}
 const openCustom=(e:FormEvent)=>{e.preventDefault();void openFile(custom.trim())}
 return <Modal title={'Edit files · '+stack.project} close={closeEditor} wide><div className="form file-editor">
  <p className="muted small">Edit or create files on <strong>{host}</strong>. Saving creates a private backup; use Update stack separately to deploy changes.</p>
  {loading?<p className="muted">Loading stack files…</p>:list&&<>
   <label>Stack files<select value={list.files.some(f=>f.path===requested)?requested:''} disabled={busy} onChange={e=>void openFile(e.target.value)}><option value="" disabled>Select a file</option>{list.files.map(f=><option key={f.path} value={f.path}>{f.path} · {f.kind}</option>)}</select></label>
   <form onSubmit={openCustom}><label>Other config file (relative to {list.working_dir})<div className="inline-field"><input value={custom} onChange={e=>setCustom(e.target.value)} placeholder="config/settings.yml" disabled={busy}/><button className="secondary" disabled={!custom.trim()||busy}>Open</button></div></label></form>
  </>}
  {list&&!creating&&<button className="secondary" disabled={busy||scheduleActive} onClick={()=>{if(discard())setCreating(true)}}>＋ Create file</button>}
  {creating&&<form className="form" onSubmit={create}><label>New file path (relative to project)<input required placeholder="config.yml" value={newPath} onChange={e=>setNewPath(e.target.value)}/></label><label>Contents<textarea rows={6} value={newContent} onChange={e=>setNewContent(e.target.value)}/></label><footer><button type="button" className="secondary" onClick={()=>setCreating(false)} disabled={busy}>Cancel</button><button className="primary" disabled={busy||scheduleActive}>Create file</button></footer></form>}
  {scheduleActive&&<p className="warning">Turn off automatic updates on this host before saving. You can still view files.</p>}
  {file&&<><div className="file-toolbar"><code>{file.path}</code><button className="secondary small" disabled={busy} onClick={()=>void openFile(requested)}>↻ Reload</button></div><label className="file-label">File contents<textarea className="file-content" aria-label="File contents" value={draft} onChange={e=>{setDraft(e.target.value);setSaved('')}} spellCheck={false} autoCorrect="off" autoCapitalize="off" autoComplete="off" wrap="off" disabled={busy}/></label><div className="file-toolbar muted small"><span>{dirty?'Unsaved changes':'No unsaved changes'}</span><span>{bytes.toLocaleString()} / {maxBytes.toLocaleString()} bytes</span></div><p className="muted small">Environment and config files may contain secrets. Use a trusted connection.</p></>}
  {error&&<p role="alert" className="error">{error}</p>}
  {saved&&<p role="status" className="success">File saved. No containers restarted.<br/>Backup: <code>{saved}</code></p>}
  <footer><button className="secondary" disabled={busy} onClick={closeEditor}>Close</button><button className="primary" disabled={busy||loading||!dirty||scheduleActive||bytes>maxBytes} onClick={()=>void save()}>{busy?'Working…':'Save file'}</button></footer>
 </div></Modal>
}
