import { useEffect, useRef, useState } from 'react';
import { PasswordInput } from './VaultPanel';
import { ApiKeyReveal } from './ApiKeyReveal';
import type { Config } from './configTypes';

type Props = {
 config:Config|null; unlocked:boolean; selectedPrefix:string; disabled:boolean;
 onAuthAttempt:()=>void; onSettings:()=>void;
 onSaveKey:(index:number,value:string)=>Promise<void>; onDisconnect:(index:number)=>Promise<void>;
};
export function VaultKeys({config,unlocked,selectedPrefix,disabled,onAuthAttempt,onSettings,onSaveKey,onDisconnect}:Props) {
 const [drafts,setDrafts]=useState<Record<number,string>>({});
 const [editing,setEditing]=useState<number|null>(null), [working,setWorking]=useState<number|null>(null);
 const [messages,setMessages]=useState<Record<number,{error?:string;notice?:string}>>({});
 const submitting=useRef(false);
 const entries=(config?.mappings ?? []).map((mapping,index)=>({mapping,index})).filter(({mapping})=>mapping.type==='api');
 const targetId=(prefix:string)=>`vault-service-${encodeURIComponent(prefix)}`;
 useEffect(()=>{if(!unlocked){setDrafts({});setEditing(null);}},[unlocked]);
 useEffect(()=>{
  if(!selectedPrefix)return;
  const target=document.getElementById(targetId(selectedPrefix));
  target?.scrollIntoView({behavior:'smooth',block:'center'});target?.focus({preventScroll:true});
 },[selectedPrefix]);
 const run = async(index:number,fn:()=>Promise<void>,notice:string) => {
  if(disabled || submitting.current || !unlocked)return;
  submitting.current=true;setWorking(index);setMessages(current=>({...current,[index]:{}}));
  try {await fn();setDrafts(current=>({...current,[index]:''}));setEditing(null);setMessages(current=>({...current,[index]:{notice}}));}
  catch(e){setMessages(current=>({...current,[index]:{error:String(e)}}));}
  finally{submitting.current=false;setWorking(null);}
 };
 return <div className="vault-key-list"><div className="vault-list-heading"><div><h3>서비스별 API 키</h3><p>키를 등록하면 보관함 저장과 서비스 연결을 함께 저장합니다.</p></div><span className="count">{entries.filter(({mapping})=>mapping.api_key_vault_ref).length} / {entries.length} 등록</span></div>
  {selectedPrefix && config && !entries.some(({mapping})=>mapping.prefix===selectedPrefix) && <p role="status">선택한 서비스가 저장된 로컬 LLM 서비스 목록에 없습니다. 먼저 서비스 설정을 저장하세요.</p>}
  {!entries.length && <div className="empty-state"><strong>저장된 로컬 LLM 서비스가 없습니다.</strong><p>서비스 설정에서 로컬 LLM 서비스를 등록하고 설정을 저장하세요.</p><button type="button" className="button-secondary" onClick={onSettings}>서비스 설정으로 이동</button></div>}
  {entries.map(({mapping,index})=>{
   const registered=!!mapping.api_key_vault_ref, blocked=disabled || working!==null || !unlocked;
   const edit=!registered || editing===index;
   return <article className={`vault-key-card ${selectedPrefix===mapping.prefix ? 'vault-key-selected' : ''}`} id={targetId(mapping.prefix)} tabIndex={-1} key={`${mapping.prefix}:${mapping.target_url}`}>
    <div className="vault-key-heading"><div><h3>{mapping.prefix}</h3><p>{mapping.target_url}</p></div><span className={registered ? 'key-badge registered' : 'key-badge'}>{registered ? '등록됨' : '미등록'}</span></div>
    {registered && !edit && <><ApiKeyReveal key={mapping.api_key_vault_ref} keyRef={mapping.api_key_vault_ref} unlocked={unlocked} active disabled={blocked} onAuthAttempt={onAuthAttempt}/><div className="vault-key-actions"><button type="button" className="text-button" disabled={blocked} onClick={()=>setEditing(index)}>키 변경</button><button type="button" className="text-button" disabled={blocked} onClick={()=>void run(index,()=>onDisconnect(index),'키 연결을 해제했습니다. 암호화 보관함의 기존 키는 유지됩니다.')}>연결 해제</button></div></>}
    {edit && <form onSubmit={event=>{event.preventDefault();void run(index,()=>onSaveKey(index,drafts[index] ?? ''),'키 등록과 서비스 연결을 저장했습니다.');}}><div className="vault-key-editor"><PasswordInput label={registered ? '변경할 API 키' : 'API 키'} value={drafts[index] ?? ''} onChange={event=>setDrafts(current=>({...current,[index]:event.target.value}))} autoComplete="off" required disabled={blocked}/><button type="submit" disabled={blocked || !drafts[index]}>{working===index ? '저장 중…' : registered ? '변경 저장' : '키 등록'}</button>{registered && <button type="button" className="button-secondary" disabled={blocked} onClick={()=>{setDrafts(current=>({...current,[index]:''}));setEditing(null);}}>취소</button>}</div></form>}
    {!unlocked && <p className="field-help">위에서 보관함 잠금을 해제하세요.</p>}
    {messages[index]?.error && <p className="error" role="alert">{messages[index].error}</p>}{messages[index]?.notice && <p role="status">{messages[index].notice}</p>}
   </article>;
  })}
  {!!entries.length && <p className="field-help vault-key-note">저장된 키는 눈 아이콘을 누르고 비밀번호로 다시 인증하면 30초 동안 표시됩니다. HTTP 대상에는 API 키가 암호화되지 않고 전송됩니다.</p>}
 </div>;
}
