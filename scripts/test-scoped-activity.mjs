import assert from 'node:assert/strict'
import {spawn,execFileSync} from 'node:child_process'
import {randomUUID} from 'node:crypto'
import {resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
assert(process.env.BATTLE_TEST_STATE_MODE==='mongo-split'&&process.env.BATTLE_MONGO_URI,'disposable replica set required')
const root=fileURLToPath(new URL('../',import.meta.url)),jar=resolve(root,'server/target/battle-ex-server-0.1.0-SNAPSHOT.jar')
const java=process.env.JAVA_HOME?resolve(process.env.JAVA_HOME,'bin/java'):'java'
const logs=new Map();
const children=new Set(),password='worker-'+randomUUID()
const env={...process.env,BATTLE_BIND:'127.0.0.1',BATTLE_PORT:'0',BATTLE_STATE_MODE:'mongo-split',
 BATTLE_MATCH_SCHEDULING:'worker',BATTLE_MATCH_WORKER_ENABLED:'false',BATTLE_MONGO_MIGRATE_LEGACY:'false',
 BATTLE_NETWORK_ISSUER_KEY_FILE:'',BATTLE_NETWORK_RELAY_DIRECTORY_FILE:'',BATTLE_NETWORK_RELAY_URL:'',BATTLE_NETWORK_RELAY_SECRET_FILE:'',
 BATTLE_COMPETITION_RESULT_ISSUER:'',BATTLE_COMPETITION_RANKED_GAMES:'',BATTLE_MODERATION_KEY_SHA256:'',BATTLE_OPERATIONS_ROOT_USERS:''}
async function start(extra={}){
 const p=spawn(java,['-jar',jar],{env:{...env,...extra},stdio:['ignore','pipe','pipe']});children.add(p);let log='',base
 await new Promise((ok,fail)=>{
  const timer=setTimeout(()=>{p.kill();fail(Error('startup timeout '+log.slice(-2500)))},90000)
  const read=b=>{log=(log+b.toString()).slice(-18000);logs.set(p,log);const m=log.match(/Netty started on port (\d+)/);if(m&&log.includes('Started BattleApplication')){clearTimeout(timer);base='http://127.0.0.1:'+m[1];ok()}}
  p.stdout.on('data',read);p.stderr.on('data',read);p.once('error',e=>{clearTimeout(timer);fail(e)});p.once('exit',code=>{clearTimeout(timer);fail(Error('server exited '+code+' '+log.slice(-3500)))})
 });return {p,base}
}
async function stop(p,signal='SIGTERM'){if(p.exitCode!==null||p.signalCode!==null)return;await new Promise(ok=>{const timer=setTimeout(()=>p.kill('SIGKILL'),8000);p.once('exit',()=>{clearTimeout(timer);ok()});p.kill(signal)})}
const latencies=[]
async function api(s,path,{token,body,method=body===undefined?'GET':'POST',status=200}={}){
 const began=performance.now()
 const r=await fetch(s.base+'/api/v1'+path,{method,headers:{...(token?{Authorization:'Bearer '+token}:{}),...(body!==undefined?{'Content-Type':'application/json'}:{})},...(body!==undefined?{body:JSON.stringify(body)}:{}),signal:AbortSignal.timeout(35000)})
 const raw=await r.text();latencies.push(performance.now()-began);assert.equal(r.status,status,method+' '+path+' '+raw.slice(0,250));return raw?JSON.parse(raw):null
}
const u=(x,extra={})=>({token:x.token,...extra}),lobby=(s,x)=>api(s,'/lobby',u(x))
const sleep=ms=>new Promise(r=>setTimeout(r,ms))
async function wait(fn){const end=Date.now()+25000;while(Date.now()<end){const v=await fn();if(v)return v;await sleep(150)}throw Error('worker timeout')}
const queue=(s,x,region)=>api(s,'/competition/queue',u(x,{body:{gameId:'cs16',mode:'CASUAL',region}}))
const account=(s,n)=>api(s,'/register',{body:{username:n+'_'+randomUUID().slice(0,8),password},status:201})

async function raw(s,path,user,body,method='POST'){
 const response=await fetch(s.base+'/api/v1'+path,{method,headers:{Authorization:'Bearer '+user.token,...(body!==undefined?{'Content-Type':'application/json'}:{})},
  ...(body!==undefined?{body:JSON.stringify(body)}:{}),signal:AbortSignal.timeout(35000)})
 const text=await response.text();return {status:response.status,data:text?JSON.parse(text):null}
}
const container=process.env.BATTLE_SPLIT_FIXTURE_CONTAINER
assert(container&&/^battle-ex-split-[0-9]+-[0-9]+$/.test(container),'disposable fixture required')
const version=()=>execFileSync('docker',['exec',container,'mongosh','--quiet','--norc','battle_ex_isolated_test','--eval','print(String(db.authority_meta.findOne({_id:"battle-authority-v2"}).version))'],{encoding:'utf8',timeout:10000}).trim()
const roomBody=(name,capacity=3)=>({name,gameId:'custom',capacity,visibility:'PUBLIC'})
const queueBody={gameId:'cs16',mode:'CASUAL',region:'asia'}
function codes(results,expected){assert.deepEqual(results.map(r=>r.status).sort((a,b)=>a-b),expected,JSON.stringify(results))}
try{
 const A=await start(),B=await start()
 const users=[]
 for(let i=0;i<8;i+=2)users.push(...await Promise.all([account(A,'scope'+i),account(B,'scope'+(i+1))]))
 const [a,b,c,d,e,f,g,h]=users
 // All registrations are committed; no scheduled workers or expired data.
 const before=version(),initial=await lobby(A,a)
 const begin=performance.now()
 const [r1,r2]=await Promise.all([raw(A,'/rooms',a,roomBody('Scoped A')),raw(B,'/rooms',b,roomBody('Scoped B'))])
 codes([r1,r2],[201,201])
 const first=r1.data,second=r2.data
 assert.equal(version(),before,'different accounts create without the global fence')
 assert((await lobby(B,a)).activityVersion>initial.activityVersion)
 const same=await Promise.all([raw(A,'/rooms',c,roomBody('Same account 1')),raw(B,'/rooms',c,roomBody('Same account 2'))])
 codes(same,[201,409])
 const own=same.find(x=>x.status===201).data
 assert.equal((await lobby(A,c)).activeRoom.id,own.id)
 const twoRooms=await Promise.all([raw(A,'/rooms/'+first.id+'/join',d,{}),raw(B,'/rooms/'+second.id+'/join',d,{})])
 codes(twoRooms,[200,409])
 const joined=twoRooms.find(x=>x.status===200).data
 assert.equal((await lobby(B,d)).activeRoom.id,joined.id)
 const last=await Promise.all([raw(A,'/rooms/'+joined.id+'/join',e,{}),raw(B,'/rooms/'+joined.id+'/join',f,{})])
 codes(last,[200,409])
 const winner=last[0].status===200?e:f,loser=winner===e?f:e
 assert.equal((await lobby(A,winner)).activeRoom.members.length,3)
 assert.equal((await lobby(B,loser)).activeRoom,null)
 // Queue and room admission conflict on the actor's session document, even
 // though they write different entity collections.
 const cross=await Promise.all([raw(A,'/competition/queue',g,queueBody),raw(B,'/rooms',g,roomBody('Queue vs create'))])
 const state=await lobby(A,g)
 if(cross[0].status===200){codes(cross,[200,409]);assert(state.competition.ticket);assert.equal(state.activeRoom,null)}
 else {codes(cross,[201,409]);assert(state.activeRoom);assert.equal(state.competition.ticket,null)}
 const prev=await lobby(A,h)
 const enqueued=await api(A,'/competition/queue',u(h,{body:queueBody}))
 assert(enqueued.ticket);assert((await lobby(B,h)).activityVersion>prev.activityVersion)
 await api(B,'/competition/queue',u(h,{method:'DELETE'}))
 const cancelled=await lobby(A,h);assert.equal(cancelled.competition.ticket,null);assert(cancelled.activityVersion>prev.activityVersion)
 assert.equal(version(),before,'admission and worker queue ingress do not update the global fence')
 console.log('PASS: concurrent independent room creation, duplicate account admission, two-room join, last seat, queue-vs-room race, monotonic activity sequence and cancellation; fence unchanged ('+Math.round(performance.now()-begin)+' ms)')
 // Race scoped creation against general logout. Either the admission was
 // committed before logout and removed, or the old session cannot admit.
 const race=await Promise.all([raw(A,'/rooms',h,roomBody('Logout race')),raw(B,'/logout',h,undefined)])
 assert.equal(race[1].status,204);assert([201,401].includes(race[0].status),JSON.stringify(race))
 await api(A,'/lobby',u(h,{status:401}))
 const fresh=await api(B,'/login',{body:{username:h.user.username,password}})
 assert.equal((await lobby(A,fresh)).activeRoom,null)
 assert.equal((await lobby(B,fresh)).competition.ticket,null)
 // A global departure must load the scoped room; a global login must load
 // and remove a scoped queue ticket. Restart confirms no hidden local state.
 await api(B,'/rooms/'+own.id+'/leave',u(c,{method:'POST',status:204}))
 await api(B,'/competition/queue',u(loser,{body:queueBody}))
 const renewed=await api(A,'/login',{body:{username:loser.user.username,password}})
 assert.equal((await lobby(B,renewed)).competition.ticket,null)
 await stop(A.p,'SIGKILL')
 const restarted=await start()
 assert.equal((await lobby(restarted,d)).activeRoom.id,joined.id)
 assert.equal((await lobby(restarted,c)).activeRoom,null)
 assert.equal((await lobby(restarted,fresh)).activeRoom,null)
 assert.equal((await lobby(restarted,renewed)).competition.ticket,null)
 console.log('PASS: general logout/login/departure conflicts with scoped writes, cleanup and restart consistency')
 console.log('M10 SCOPED ACTIVITY INTEGRATION PASS')
}catch(e){for(const [p,log] of logs)console.error('Fixture JVM '+p.pid+': '+log.split('\n').filter(l=>/ERROR|Exception|Caused by|Split MongoDB/.test(l)).slice(-12).join('\n'));throw e}
finally{await Promise.all([...children].map(p=>stop(p)))}
