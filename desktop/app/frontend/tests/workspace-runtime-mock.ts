// Browser-only UI fixture. Never reads the user's configuration or calls a server.
let running=false,unlocked=false,modelReady=false,modelPolls=0;
let webServices=[{name:'그룹웨어',listen:'127.0.0.1:18082',target:'https://groupware.example.test/',mode:'http'},{name:'메일',listen:'127.0.0.1:18083',target:'https://mail.example.test/',mode:'http'},{name:'Confluence',listen:'127.0.0.1:18084',target:'https://wiki.example.test/',mode:'http'}];
let config={decision:{enabled:true,model:'vllm-sr/Decision-2.0-Kai-0.6B'},listen:'172.16.100.205:4040',lan_http:true,mappings:[
 {name:'myBee',prefix:'/web/mybee',target_url:'http://172.16.10.248:3000',type:'web',lan_web_port:4048,entry_path:'/VO00',rewrite_origin:true},
 {name:'그룹웨어',prefix:'/web/groupware',target_url:'https://gw.example.test',type:'web',lan_web_port:4043,https:{cert_file:'/example/server.pem',key_file:'/example/server-key.pem',ca_file:'/example/trust-ca.crt'}},
 {name:'Qwen',prefix:'/llm/qwen',target_url:'http://192.168.20.242:12000',type:'api',api_key_vault_ref:'fixture-key-reference'}
]};
export const Call={ByName:async(name:string,...args:any[])=>{
 const method=name.split('.').at(-1);
 switch(method){
  case 'LoadWebServices':return structuredClone(webServices);
  case 'SaveWebServices':webServices=structuredClone(args[0]);return;
  case 'HAProxyStatus':return {running:true,services:structuredClone(webServices),error:''};
  case 'StoredRequestMonitoring':return storedFixture(args[0]);
  case 'RequestMonitoring':return {now:new Date().toISOString(),since:new Date().toISOString(),until:new Date().toISOString(),collected_since:null,observed:false,running:false,supported:true,incomplete:false,dropped_events:0,current_active:0,metrics:{incoming:0,ended:0,known:0,errors4:0,errors5:0,p50_ms:null,p95_ms:null,active:0},catalog:[],services:[],clients:[],points:[],errors:[],records:[],detail_count:0,detail_limited:false};
  case 'MonitoringHistory':return {status:{enabled:true,path:'/project/logs',dropped:0},hours:Array.from({length:args[0].hours},(_,i)=>({hour:new Date(Date.parse(args[0].start)+i*3600000).toISOString(),ended:i%5===0?15+i%8:0,known:i%5===0?15+i%8:0,errors4:i%5===0?2:0,errors5:i%10===0?1:0,histogram:Array.from({length:96},(_,j)=>j===30&&i%5===0?12:0)}))};
  case 'UsageHistory':return {status:{enabled:true,path:'/project/logs',dropped:0},hours:Array.from({length:args[0].hours},(_,i)=>{const factor=args[0].network==='192.168.10.0/24'?.35:args[0].network?0:1;return {hour:new Date(Date.parse(args[0].start)+i*3600000).toISOString(),services:{'/web/confluence':i===12?Math.round(1152*factor):0, '/web/groupware':i===12?Math.round(185*factor):i===36?Math.round(213*factor):0,'/web/mail':i===12?Math.round(94*factor):0,'Gateway / 서비스 미지정':i===12?Math.round(13*factor):0,'/web/openwebui':i===12?Math.round(7*factor):0}}})};
  case 'OpenHistoryFolder':return;
  case 'ViewState':return {state:running?'running':'stopped',saved_version:'fixture',running_version:'',pending_apply:false,services:[],Recent:[],Total:0,Errors4:0,Errors5:0};
  case 'Saved':return structuredClone(config);
  case 'PlatformInfo':return {os:'linux',supported:false,connected:false};
  case 'ModelAvailability':return {reachable:modelReady,models:modelReady?['vllm-sr/Decision-2.0-Kai-0.6B']:[]};
  case 'ModelStatus':if(modelPolls>0){modelPolls--;if(modelPolls===0)modelReady=true;}return {busy:modelPolls>0,failed:false,message:''};
  case 'VaultState':return {exists:true,unlocked,failures:0,retry_at:'1970-01-01T00:00:00Z',reset_allowed:false};
  case 'UnlockVault':if(args[0]!=='fixture-password')throw new Error('테스트 비밀번호가 일치하지 않습니다.');unlocked=true;return;
  case 'ModelPrerequisites':return {supported:true,os:'linux',runtime_installed:true,connected:true,memory_known:true,model_ready:modelReady,running_model:''};
  case 'ModelActionForModel':modelPolls=3;return;
  case 'Start':running=true;return;
  case 'Stop':running=false;return;
  case 'RoutePlans':case 'RouteStatuses':case 'NetworkInterfaces':case 'DefaultNetworkRoutes':return [];
  case 'NetworkAddresses':return [{interface:'fixture',address:'172.16.100.205',cidr:'172.16.100.0/24',loopback:false}];
  case 'MappingIssues':return args[0].mappings.flatMap((m:any,index:number)=>!m.target_url?[{index,prefix:m.prefix,field:'target_url',message:'대상 URL을 입력하세요.'}]:m.entry_path&&!m.entry_path.startsWith('/')?[{index,prefix:m.prefix,field:'entry_path',message:'시작 페이지는 /로 시작해야 합니다.'}]:[]);
  case 'Save':config=structuredClone(args[0]);return;
  case 'Apply':config=structuredClone(args[0]);running=true;return;
  case 'Check':return;
  case 'PrepareServiceHTTPS':return {cert_file:'/example/server.pem',key_file:'/example/server-key.pem',ca_file:'/example/trust-ca.crt'};
  default:return {};
 }
}};

function storedFixture(q:any){
 const until=new Date(q.until||Date.now()),start=new Date(until.valueOf()-q.minutes*60000),bucket=q.minutes===1440?60:360;
 const metric=(records:any[])=>({incoming:0,ended:records.length,known:records.length,errors4:0,errors5:records.filter(r=>r.status>=500).length,p50_ms:records.some(r=>r.kind==='http')?2:null,p95_ms:records.some(r=>r.kind==='http')?4:null,active:0});
 let records=Array.from({length:66},(_,i)=>({run_id:'fixture-run',request_id:String(1000-i).padStart(32,'0'),server_id:i%2?'/web/mybee':'/llm/qwen',prefix:i%2?'/web/mybee':'/llm/qwen',config_version:'',time:new Date(until.valueOf()-(i===65?2*86400000:(i+1)*60000)).toISOString(),started_at:new Date(until.valueOf()-(i+1)*60000-200000).toISOString(),method:'GET',kind:i%3?'http':'sse',status:i%7===0?503:200,status_source:'',outcome:i%7===0?'failed':'completed',error_code:i%7===0?'upstream_5xx':'',error_stage:'response',duration_ns:2000000,client_ip:i%2?'192.168.10.5':'192.168.20.8'})).filter(r=>Date.parse(r.time)>=start.valueOf());
 let since=start,end=until;
 if(q.minute){since=new Date(Math.max(start.valueOf(),q.minute*60000));end=new Date(Math.min(until.valueOf(),q.minute*60000+bucket*60000));records=records.filter(r=>Date.parse(r.time)>=since.valueOf()&&Date.parse(r.time)<end.valueOf());}
 const catalog=[...new Set(records.map(r=>r.prefix))].map(prefix=>({id:prefix,prefix,enabled:false}));
 records=records.filter(r=>(!q.service||q.service===r.server_id)&&(!q.kind||q.kind===r.kind)&&(!q.outcome||q.outcome===r.outcome)&&(!q.error||q.error===r.error_code));
 const clients=[...new Set(records.map(r=>r.client_ip))].map(ip=>({ip,...metric(records.filter(r=>r.client_ip===ip)),last:records.find(r=>r.client_ip===ip)?.time}));
 records=records.filter(r=>!q.client||r.client_ip===q.client);
 const services=catalog.map(s=>({...s,...metric(records.filter(r=>r.prefix===s.id)),last:records.find(r=>r.prefix===s.id)?.time||null}));
 const detail_count=records.length;
 const page=records.filter(r=>!q.before||r.time<q.before.time||(r.time===q.before.time&&r.request_id<q.before.request_id)).slice(0,51);
 const last=page[49];const next_cursor=page.length>50?{time:last.time,run_id:last.run_id,request_id:last.request_id}:undefined;
 const points=Array.from({length:Math.ceil((end.valueOf()-Math.floor(since.valueOf()/(bucket*60000))*bucket*60000)/(bucket*60000))},(_,i)=>{const time=new Date(Math.floor(since.valueOf()/(bucket*60000))*bucket*60000+i*bucket*60000);const group=records.filter(r=>Date.parse(r.time)>=time.valueOf()&&Date.parse(r.time)<time.valueOf()+bucket*60000);return {time:time.toISOString(),observed:group.length>0,...metric(group)}});
 return {stored:true,bucket_minutes:bucket,next_cursor,now:new Date().toISOString(),since:since.toISOString(),until:end.toISOString(),collected_since:records.at(-1)?.time,observed:records.length>0,running:false,supported:true,incomplete:false,dropped_events:0,current_active:0,catalog,services,clients,points,metrics:metric(records),records:page.slice(0,50),errors:records.some(r=>r.error_code)?[{code:'upstream_5xx',count:records.filter(r=>r.error_code).length}]:[],detail_count,detail_limited:false};
}
