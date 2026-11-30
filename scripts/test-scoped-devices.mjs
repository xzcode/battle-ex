import assert from 'node:assert/strict'
import {spawn,execFileSync} from 'node:child_process'
import {generateKeyPairSync,randomBytes,randomUUID,createHash,sign} from 'node:crypto'
import {mkdtempSync,writeFileSync,rmSync} from 'node:fs'
import {tmpdir} from 'node:os'
import {resolve,join} from 'node:path'
import {fileURLToPath} from 'node:url'

assert(process.env.BATTLE_MONGO_URI&&process.env.BATTLE_TEST_STATE_MODE==='mongo-split','isolated replica set required')
const container=process.env.BATTLE_SPLIT_FIXTURE_CONTAINER
assert(container&&/^battle-ex-split-[0-9]+-[0-9]+$/.test(container),'disposable fixture required')
const root=fileURLToPath(new URL('../',import.meta.url)),jar=resolve(root,'server/target/battle-ex-server-0.1.0-SNAPSHOT.jar')
const java=process.env.JAVA_HOME?resolve(process.env.JAVA_HOME,'bin/java'):'java'
const tmp=mkdtempSync(join(tmpdir(),'battle-devices-')),children=new Set()
const pub=k=>k.publicKey.export({format:'der',type:'spki'}).subarray(-32).toString('hex')
const issuer=generateKeyPairSync('ed25519'),issuerFile=join(tmp,'issuer.key'),secretFile=join(tmp,'relay.secret')
writeFileSync(issuerFile,issuer.privateKey.export({format:'der',type:'pkcs8'}).subarray(-32).toString('hex')+pub(issuer)+'\n',{mode:0o600})
writeFileSync(secretFile,randomBytes(32).toString('hex')+'\n',{mode:0o600})
const env={...process.env,BATTLE_BIND:'127.0.0.1',BATTLE_PORT:'0',BATTLE_STATE_MODE:'mongo-split',
 BATTLE_MATCH_SCHEDULING:'worker',BATTLE_MATCH_WORKER_ENABLED:'false',BATTLE_MONGO_MIGRATE_LEGACY:'false',
 BATTLE_NETWORK_ISSUER_KEY_FILE:issuerFile,BATTLE_NETWORK_RELAY_DIRECTORY_FILE:'',
 BATTLE_NETWORK_RELAY_URL:'wss://127.0.0.1:19444/relay/v1',BATTLE_NETWORK_RELAY_SECRET_FILE:secretFile,
 BATTLE_NETWORK_ICE:'false',BATTLE_NETWORK_INSTANCE_FENCE:'false',BATTLE_NETWORK_CAPACITY_RESERVATIONS:'false',
 BATTLE_COMPETITION_RESULT_ISSUER:'',BATTLE_COMPETITION_RANKED_GAMES:'',BATTLE_MODERATION_KEY_SHA256:'',BATTLE_OPERATIONS_ROOT_USERS:''}
async function start(){
 const p=spawn(java,['-jar',jar],{env,stdio:['ignore','pipe','pipe']});children.add(p)
 let base,log=''
 await new Promise((ok,fail)=>{
  const timer=setTimeout(()=>{p.kill();fail(Error('startup timeout '+log.slice(-4000)))},45000)
  const read=b=>{log=(log+b.toString()).slice(-30000);const m=log.match(/Netty started on port (\d+)/);if(m&&log.includes('Started BattleApplication')){clearTimeout(timer);base='http://127.0.0.1:'+m[1];ok()}}
  p.stdout.on('data',read);p.stderr.on('data',read);p.once('error',e=>{clearTimeout(timer);fail(e)});p.once('exit',code=>{clearTimeout(timer);fail(Error('server exited '+code+' '+log.slice(-9000)))})
 });return {p,base}
}
async function stop(p){if(p.exitCode!==null||p.signalCode!==null)return;await new Promise(ok=>{const timer=setTimeout(()=>p.kill('SIGKILL'),8000);p.once('exit',()=>{clearTimeout(timer);ok()});p.kill('SIGTERM')})}
async function request(s,path,{token,body,method=body===undefined?'GET':'POST'}={}){
 const r=await fetch(s.base+'/api/v1'+path,{method,headers:{...(token?{Authorization:'Bearer '+token}:{}),...(body!==undefined?{'Content-Type':'application/json'}:{})},...(body!==undefined?{body:JSON.stringify(body)}:{}),signal:AbortSignal.timeout(20000)})
 const raw=await r.text();return {status:r.status,body:raw?JSON.parse(raw):null}
}
async function api(s,path,args,status=200){const r=await request(s,path,args);assert.equal(r.status,status,path+' '+JSON.stringify(r.body));return r.body}
const password='test-'+randomUUID()
async function account(s,label){return api(s,'/register',{body:{username:'device_'+label+'_'+randomUUID().slice(0,8),password}},201)}
function proof(token,id,wg){
 const identityKey=pub(id),wireguardKey=typeof wg==='string'?wg:pub(wg)
 const digest=createHash('sha256').update(token).digest('hex')
 const message=Buffer.from('battle-ex/device/v1\0'+digest+'\n'+identityKey+'\n'+wireguardKey)
 return {identityKey,wireguardKey,proof:sign(null,message,id.privateKey).toString('base64url')}
}
const ed=()=>generateKeyPairSync('ed25519'),wg=()=>generateKeyPairSync('x25519')
const enroll=(s,u,id,w,status=200)=>api(s,'/network/device',{token:u.token,body:proof(u.token,id,w)},status)
const db=expr=>execFileSync('docker',['exec',container,'mongosh','--quiet','--norc','battle_ex_isolated_test','--eval',expr],{encoding:'utf8',timeout:15000}).trim()
const version=()=>db('print(String(db.authority_meta.findOne({_id:"battle-authority-v2"}).version))')
const disconnect=(s,u)=>api(s,'/network/disconnect',{token:u.token,method:'POST'},204)
let A,B
try{
 A=await start();B=await start()
 const [a,b,c,d,e,f]=await Promise.all(['a','b','c','d','e','f'].map((label,i)=>account(i%2?A:B,label)))
 const first=ed(),firstWG=ed(),rival=ed(),rivalWG=wg()
 const v=version()
 // Two accounts on separate authorities claim the same key material.
 const race=await Promise.all([request(A,'/network/device',{token:a.token,body:proof(a.token,first,firstWG)}),
  request(B,'/network/device',{token:b.token,body:proof(b.token,first,firstWG)})])
 assert.deepEqual(race.map(x=>x.status).sort(),[200,403],JSON.stringify(race))
 const owner=race[0].status===200?a:b,loser=owner===a?b:a
 const refresh=await enroll(B,owner,first,firstWG)
 assert.equal(refresh.issuer,pub(issuer))
 await enroll(A,owner,rival,rivalWG,409)
 // Cross-field duplicates cannot be claimed, in either direction.
 await enroll(A,loser,rival,pub(first),403)
 await enroll(B,loser,firstWG,rivalWG,403)
 await api(A,'/network/device',{token:loser.token,body:proof(owner.token,rival,rivalWG)},403)
 await api(B,'/network/device',{body:proof(owner.token,rival,rivalWG)},401)
 // Concurrent independent keys should both succeed with no global commit.
 await Promise.all([enroll(A,c,ed(),wg()),enroll(B,d,ed(),wg())])
 assert.equal(version(),v,'scoped enrollment must not advance global metadata')
 console.log('PASS: cross-instance key race, both cross-type collision directions, possession proof, replacement policy, independent enrollment')
 await disconnect(A,owner)
 await enroll(B,loser,first,firstWG)
 assert.equal(version(),v,'disconnect and key reuse must not advance global metadata')
 // Old account session still exists in network_devices after logout.
 // A new claimant may reclaim it only after that session is revoked.
 await api(A,'/logout',{token:loser.token,method:'POST'},204)
 const staleFence=version()
 await enroll(B,e,first,firstWG)
 assert.equal(version(),staleFence,'stale key reclamation must not advance global metadata')
 await enroll(A,f,first,firstWG,403)
 console.log('PASS: disconnected and revoked-session keys become reusable without global write or duplicate owners')
 const originalUser=e.user
 const replacement=await api(A,'/login',{body:{username:originalUser.username,password}})
 await api(B,'/network/device',{token:e.token,body:proof(e.token,first,firstWG)},401)
 const loginFence=version()
 await enroll(B,replacement,first,firstWG)
 assert.equal(version(),loginFence)
 // Cross-session replacement with genuinely new keys is allowed.
 await disconnect(B,replacement)
 await enroll(A,replacement,ed(),wg())
 await enroll(B,f,first,firstWG)
 assert.equal(version(),loginFence)
 await Promise.all([stop(A.p),stop(B.p)])
 A=await start()
 await enroll(A,replacement,first,firstWG,409)
 await enroll(A,f,first,firstWG)
 assert.equal(version(),loginFence)
 const indexed=db('const i=db.network_devices.getIndexes().find(x=>x.name==="unique_device_key_across_types");print(String(!!(i&&i.unique&&i.sparse)))')
 assert.equal(indexed,'true')
 console.log('PASS: session replacement, explicit disconnect, key reuse, restart, unique multikey index')
}finally{await Promise.all([...children].map(p=>stop(p)));rmSync(tmp,{recursive:true,force:true})}
