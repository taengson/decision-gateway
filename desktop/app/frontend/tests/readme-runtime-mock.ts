// Documentation-only RPC fixture. All addresses and traffic are synthetic.
// No request is forwarded to the real app, Gateway, model or key vault.
import {Call as fixture} from './workspace-runtime-mock';
const model='vllm-sr/Decision-2.0-Kai-0.6B';
const config={listen:'192.0.2.10:4040',lan_http:true,decision:{enabled:true,model},mappings:[
 {name:'문서',prefix:'/web/confluence',target_url:'https://docs.example.test',type:'web',lan_web_port:4041,public_host:'',entry_path:'/'},
 {name:'그룹웨어',prefix:'/web/groupware',target_url:'https://portal.example.test',type:'web',lan_web_port:4042,https:{cert_file:'/example/tls/server.crt',key_file:'/example/tls/server.key',ca_file:'/example/tls/ca.crt'}},
 {name:'메일',prefix:'/web/mail',target_url:'https://mail.example.test',type:'web',lan_web_port:4043},
 {name:'Open WebUI',prefix:'/web/openwebui',target_url:'http://198.51.100.20:8080',type:'web',lan_web_port:4044},
 {name:'AI 채팅',prefix:'/llm/chat',target_url:'https://llm.example.test/v1',type:'api',api_key_vault_ref:'example-reference',model_aliases:[{alias:'chat',model:'example-model'}]},
 {name:'코드 모델',prefix:'/llm/code',target_url:'https://code.example.test/v1',type:'api',model_aliases:[{alias:'code',model:'example-code-model'}]}
],model_pools:[{prefix:'/models',candidates:[{service:'/llm/chat',alias:'chat'},{service:'/llm/code',alias:'code'}]}]};
const prereq={supported:true,os:'darwin',runtime_installed:true,connected:true,memory_known:true,memory_bytes:10737418240,container_runtime:'docker',container_context:'colima',runtime_source:'auto',command_found:true,model_ready:true,running_model:model};
export const Call={ByName:async(name:string,...args:any[])=>{
 const method=name.split('.').at(-1);
 switch(method){
  case 'Saved':return structuredClone(config);
  case 'ViewState':return {state:'running',saved_version:'example',running_version:'example',pending_apply:false,services:[],Recent:[],Total:2450,Errors4:12,Errors5:2};
  case 'VaultState':return {exists:true,unlocked:true,failures:0,retry_at:'1970-01-01T00:00:00Z',reset_allowed:false};
  case 'ModelAvailability':return {reachable:true,models:[model]};
  case 'ModelStatus':return {busy:false,failed:false,message:'',summary:''};
  case 'PlatformInfo':case 'ModelPrerequisites':return prereq;
  case 'ColimaInfo':return {status:'Running',cpus:4,memory:10737418240,disk:107374182400,host_memory:34359738368};
  case 'ContainerMemory':return {runtime:'docker',context:'colima',bytes:10737418240};
  case 'UsageHistory':return {status:{enabled:true,path:'/example/logs',dropped:0},hours:Array.from({length:args[0].hours},(_,i)=>{const h=i%24,day=Math.floor(i/24),factor=args[0].network?.startsWith('192.0.2.')?.6:1;const peak=h>=8&&h<=19?Math.sin((h-8)/11*Math.PI):.03;return {hour:new Date(Date.parse(args[0].start)+i*3600000).toISOString(),services:{'/web/confluence':Math.round(factor*(20+peak*96)*(1+day*.03)), '/web/groupware':Math.round(factor*(8+peak*60)), '/web/mail':Math.round(factor*(3+peak*32)), '/web/openwebui':Math.round(factor*(1+peak*18)), '/llm/chat':Math.round(factor*(h>=10&&h<=22?25+Math.sin(h)*10:2))}}})};
  case 'RoutePlans':return [{network:'198.51.100.0/24',gateway:'192.0.2.1'}];
  case 'RouteStatuses':return [{network:'198.51.100.0/24',gateway:'192.0.2.1',state:'applied',interface:'en0',selected_gateway:'192.0.2.1',selected_network:'198.51.100.0/24',message:''}];
  case 'NetworkInterfaces':return [{name:'en0',up:true,loopback:false,ipv4:['192.0.2.10/24'],address_error:false},{name:'en1',up:true,loopback:false,ipv4:['203.0.113.10/24'],address_error:false}];
  case 'DefaultNetworkRoutes':return [{interface:'en0',gateway:'192.0.2.1',scoped:false},{interface:'en1',gateway:'203.0.113.1',scoped:true}];
  case 'NetworkAddresses':return [{interface:'en0',address:'192.0.2.10',cidr:'192.0.2.0/24',loopback:false}];
  case 'RequestMonitoring':case 'StoredRequestMonitoring':{
   const result=await fixture.ByName('main.Service.StoredRequestMonitoring',{...args[0],minutes:args[0].minutes>60?args[0].minutes:1440,until:args[0].until||new Date().toISOString()});
   const scrub=(s:string)=>s.replaceAll('/llm/qwen','/llm/chat').replaceAll('/web/mybee','/web/confluence').replaceAll('192.168.20.8','198.51.100.25').replaceAll('192.168.10.5','192.0.2.25');
   return JSON.parse(scrub(JSON.stringify(result)));
  }
  default:throw new Error('문서 캡처에서는 설정 변경이나 실제 실행을 지원하지 않습니다: '+method);
 }
}};
