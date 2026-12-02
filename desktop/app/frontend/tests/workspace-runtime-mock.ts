// Browser-only UI fixture. Never reads the user's configuration or calls a server.
let running=false,unlocked=false,modelReady=false,modelPolls=0;
let config={decision:{enabled:true,model:'vllm-sr/Decision-2.0-Kai-0.6B'},listen:'172.16.100.205:4040',lan_http:true,mappings:[
 {name:'myBee',prefix:'/web/mybee',target_url:'http://172.16.10.248:3000',type:'web',lan_web_port:4048,entry_path:'/VO00',rewrite_origin:true},
 {name:'그룹웨어',prefix:'/web/groupware',target_url:'https://gw.example.test',type:'web',lan_web_port:4043,https:{cert_file:'/example/server.pem',key_file:'/example/server-key.pem',ca_file:'/example/trust-ca.crt'}},
 {name:'Qwen',prefix:'/llm/qwen',target_url:'http://192.168.20.242:12000',type:'api',api_key_vault_ref:'fixture-key-reference'}
]};
export const Call={ByName:async(name:string,...args:any[])=>{
 const method=name.split('.').at(-1);
 switch(method){
  case 'RequestMonitoring':return {now:new Date().toISOString(),since:new Date().toISOString(),until:new Date().toISOString(),collected_since:null,observed:false,running:false,supported:true,incomplete:false,dropped_events:0,current_active:0,metrics:{incoming:0,ended:0,known:0,errors4:0,errors5:0,p50_ms:null,p95_ms:null,active:0},catalog:[],services:[],clients:[],points:[],errors:[],records:[],detail_count:0,detail_limited:false};
  case 'MonitoringHistory':return {status:{enabled:true,path:'/project/logs',dropped:0},hours:Array.from({length:args[0].hours},(_,i)=>({hour:new Date(Date.parse(args[0].start)+i*3600000).toISOString(),ended:i%5===0?15+i%8:0,known:i%5===0?15+i%8:0,errors4:i%5===0?2:0,errors5:i%10===0?1:0,histogram:Array.from({length:96},(_,j)=>j===30&&i%5===0?12:0)}))};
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
