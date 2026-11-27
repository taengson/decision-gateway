import { useEffect, useState } from 'react';
import { Call } from '@wailsio/runtime';
import { PasswordInput, type VaultState } from './VaultPanel';

const call = <T,>(method:string,...args:unknown[]):Promise<T> => Call.ByName(`main.Service.${method}`,...args);
type Props = {disabled:boolean; onBusy:(busy:boolean)=>void; onRegistered:(ref:string)=>void; onSessionChange:(unlocked:boolean)=>void; onManage:()=>void};

// Initial registration belongs to the service editor, including inline vault
// setup/unlock. Only the opaque key reference leaves this component.
export function InitialApiKey({disabled,onBusy,onRegistered,onSessionChange,onManage}:Props) {
 const [value,setValue]=useState(''), [password,setPassword]=useState(''), [repeat,setRepeat]=useState('');
 const [vault,setVault]=useState<VaultState|null>(null), [mode,setMode]=useState<'unlock'|'create'|null>(null);
 const [pending,setPending]=useState(false), [error,setError]=useState(''), [now,setNow]=useState(Date.now());
 useEffect(()=>{if(!mode)return;const timer=setInterval(()=>setNow(Date.now()),1000);return ()=>clearInterval(timer);},[mode]);
 const wait=vault ? Math.max(0,Math.ceil((Date.parse(vault.retry_at)-now)/1000)) : 0;
 const register = async () => {
  if(disabled || pending || !value.trim() || (mode==='unlock' && wait>0))return;
  if(mode==='create' && password!==repeat){setError('비밀번호가 일치하지 않습니다.');return;}
  setPending(true);onBusy(true);setError('');
  try {
   if(mode==='unlock')await call('UnlockVault',password);
   if(mode==='create')await call('CreateVault',password);
   const state=await call<VaultState>('VaultState');setVault(state);setNow(Date.now());onSessionChange(state.unlocked);
   if(!state.unlocked){setMode(state.exists ? 'unlock' : 'create');return;}
   const ref=await call<string>('StoreAPIKey',value);
   setValue('');onRegistered(ref);
  } catch(e){
   setError(String(e));
   try {const state=await call<VaultState>('VaultState');setVault(state);setNow(Date.now());onSessionChange(state.unlocked);}catch{/* Keep the original operation error. */}
  } finally {setPassword('');setRepeat('');setPending(false);onBusy(false);}
 };
 return <div className="initial-api-key"><form onSubmit={event=>{event.preventDefault();void register();}}>
  <div className="vault-key-editor"><PasswordInput label="API 키" placeholder="이 서비스의 API 키 입력" autoComplete="off" required disabled={disabled || pending} value={value} onChange={event=>setValue(event.target.value)}/>{!mode && <button type="submit" disabled={disabled || pending || !value.trim()}>{pending ? '등록 중…' : '키 등록'}</button>}</div>
  {mode && <div className="initial-key-auth"><p>{mode==='unlock' ? '보관함 잠금을 해제하고 입력한 키를 등록합니다.' : '처음 사용할 보관함 비밀번호를 정하면 입력한 키를 등록합니다.'}</p>
   <PasswordInput label={mode==='unlock' ? '보관함 비밀번호' : '새 보관함 비밀번호'} autoComplete={mode==='unlock' ? 'current-password' : 'new-password'} autoFocus required minLength={mode==='create' ? 8 : undefined} maxLength={1024} disabled={disabled || pending || (mode==='unlock' && wait>0)} value={password} onChange={event=>setPassword(event.target.value)}/>
   {mode==='create' && <><PasswordInput label="새 비밀번호 확인" autoComplete="new-password" required maxLength={1024} disabled={disabled || pending} value={repeat} onChange={event=>setRepeat(event.target.value)}/><p className="field-help">최소 8자입니다. 비밀번호를 잊으면 보관함 초기화와 키 재입력이 필요합니다.</p></>}
   {mode==='unlock' && wait>0 && <p role="status">{wait}초 후 다시 입력할 수 있습니다.</p>}
   <div className="actions"><button type="button" className="button-secondary" disabled={disabled || pending} onClick={()=>{setMode(null);setPassword('');setRepeat('');setError('');}}>취소</button><button type="submit" disabled={disabled || pending || !password || (mode==='unlock' && wait>0)}>{mode==='unlock' ? '잠금 해제하고 키 등록' : '보관함 만들고 키 등록'}</button>{vault?.reset_allowed && <button type="button" className="text-button" disabled={disabled || pending} onClick={onManage}>비밀번호 분실 · 보관함 초기화</button>}</div>
  </div>}
  {error && <p className="error" role="alert">{error}</p>}
  <p className="field-help">키는 암호화 보관함에 저장합니다. 등록 후 서비스 설정을 저장하면 연결됩니다.</p>
 </form></div>;
}
