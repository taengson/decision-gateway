// Browser-only UI fixture. Never reads the user's configuration or calls a server.
let config={listen:'172.16.100.205:4040',lan_http:true,mappings:[
 {name:'myBee',prefix:'/web/mybee',target_url:'http://172.16.10.248:3000',type:'web',lan_web_port:4048,entry_path:'/VO00',rewrite_origin:true},
 {name:'그룹웨어',prefix:'/web/groupware',target_url:'https://gw.example.test',type:'web',lan_web_port:4043,https:{cert_file:'/example/server.pem',key_file:'/example/server-key.pem',ca_file:'/example/trust-ca.crt'}},
 {name:'Qwen',prefix:'/llm/qwen',target_url:'http://192.168.20.242:12000',type:'api',api_key_vault_ref:'fixture-key-reference'}
]};
export const Call={ByName:async(name:string,...args:any[])=>{
 const method=name.split('.').at(-1);
 switch(method){
  case 'ViewState':return {state:'stopped',saved_version:'fixture',running_version:'',pending_apply:false,services:[],Recent:[],Total:0,Errors4:0,Errors5:0};
  case 'Saved':return structuredClone(config);
  case 'PlatformInfo':return {os:'linux',supported:false,connected:false};
  case 'ModelAvailability':return {reachable:false,models:[]};
  case 'ModelStatus':return {busy:false,failed:false,message:''};
  case 'RoutePlans':case 'RouteStatuses':case 'NetworkInterfaces':case 'DefaultNetworkRoutes':return [];
  case 'NetworkAddresses':return [{interface:'fixture',address:'172.16.100.205',cidr:'172.16.100.0/24',loopback:false}];
  case 'MappingIssues':return args[0].mappings.flatMap((m:any,index:number)=>!m.target_url?[{index,prefix:m.prefix,field:'target_url',message:'대상 URL을 입력하세요.'}]:m.entry_path&&!m.entry_path.startsWith('/')?[{index,prefix:m.prefix,field:'entry_path',message:'시작 페이지는 /로 시작해야 합니다.'}]:[]);
  case 'Save':case 'Apply':config=structuredClone(args[0]);return;
  case 'Check':return;
  case 'PrepareServiceHTTPS':return {cert_file:'/example/server.pem',key_file:'/example/server-key.pem',ca_file:'/example/trust-ca.crt'};
  default:return {};
 }
}};
