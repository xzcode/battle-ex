export type User={id:string;username:string}
export type RoomState='WAITING'|'IN_GAME'
export type Visibility='PUBLIC'|'PRIVATE'
export type GameBuild={gameId:string;sha256:string;fileVersion:string|null;architecture:string}
export type Member={userId:string;ready:boolean;gameBuild?:GameBuild|null}
export type RoomSummary={id:string;name:string;gameId:string;capacity:number;occupancy:number;state:RoomState}
export type Room={id:string;networkId:string;name:string;gameId:string;capacity:number;visibility:Visibility;host:string;state:RoomState;revision:number;membershipRevision:number;members:Member[]}
export type Lobby={user:User;revision:number;signedInUsers:number;rooms:RoomSummary[];activeRoom:Room|null;memberNames:Record<string,string>;competition?:CompetitionView;moderationConfigured?:boolean;operationsConfigured?:boolean;compactRooms?:boolean;publicRoomCount?:number;activityVersion?:number}
export type PublicRoomPage={revision:number;offset:number;total:number;entries:RoomSummary[]}
export type Login={token:string;expiresAt:string;user:User}
export class ApiError extends Error {constructor(public status:number,message:string){super(message)}}
export function serverOrigin(raw:string):string{
  const u=new URL(raw.trim())
  const loopback=['localhost','127.0.0.1','[::1]'].includes(u.hostname)
  if(u.protocol!=='https:' && !(u.protocol==='http:'&&loopback)) throw new Error('Use HTTPS for a remote server.')
  if(u.username||u.password||u.search||u.hash||u.pathname!=='/')throw new Error('Enter the server origin, without a path or credentials.')
  return u.origin
}
export async function request<T>(origin:string,path:string,token:string|null=null,method='GET',body?:unknown,moderatorKey?:string):Promise<T>{
  const res=await fetch(origin+'/api/v1'+path,{
    method,credentials:'omit',cache:'no-store',redirect:'error',
    headers:{...(token?{Authorization:'Bearer '+token}:{}),...(moderatorKey?{'X-Battle-Moderator':moderatorKey}:{}),...(body!==undefined?{'Content-Type':'application/json'}:{})},
    ...(body!==undefined?{body:JSON.stringify(body)}:{}),signal:AbortSignal.timeout(15000)
  })
  if(!res.ok){
    const result=await res.json().catch(()=>({}))
    throw new ApiError(res.status,typeof result.error==='string'?result.error:'HTTP '+res.status)
  }
  return (res.status===204?undefined:await res.json()) as T
}
export function lobbySocket(origin:string,token:string,receive:(lobby:Lobby)=>void,onStatus:(connected:boolean)=>void):WebSocket{
  const url=new URL('/ws/lobby',origin);url.protocol=url.protocol==='https:'?'wss:':'ws:'
  const ws=new WebSocket(url)
  ws.onopen=()=>{ws.send(JSON.stringify({type:'authenticate',token,compact:true}))}
  ws.onmessage=e=>{try{const msg=JSON.parse(e.data);if(msg.type==='lobby'&&msg.data?.user){onStatus(true);receive(msg.data)}}catch{ws.close(1002)}}
  ws.onclose=()=>onStatus(false)
  ws.onerror=()=>{ws.close()}
  return ws
}


export type MatchMode='CASUAL'|'RANKED'|'TOURNAMENT'
export type MatchRecord={id:string;roomId:string;gameId:string;mode:MatchMode;players:User[];state:string;createdAt:number;startedAt:number|null;endedAt:number|null;resultDeadline:number|null;outcome:'WIN'|'DRAW'|null;winnerId:string|null;ratingChanges:{userId:string;before:number;after:number}[]}
export type CompetitionView={ticket:{user:User;gameId:string;mode:MatchMode;queuedAt:number;region?:string}|null;match:MatchRecord|null;awaitingResult:MatchRecord|null;rankedGames:string[]}
export type Leaderboard={gameId:string;offset:number;total:number;entries:{rank:number;rating:{gameId:string;user:User;points:number;played:number;wins:number;draws:number;losses:number}}[]}
export type MatchHistory={offset:number;total:number;entries:MatchRecord[]}


export type ReplayRecord={id:string;matchId:string;uploader:User;gameId:string;filename:string;sha256:string;bytes:number;createdAt:number}
export type MatchDetail={match:MatchRecord;replays:ReplayRecord[];sharingStatus:boolean;publicStatus:boolean}
export type LiveMatch={matchId:string;gameId:string;mode:MatchMode;players:User[];startedAt:number}
export type Page<T>={offset:number;total:number;entries:T[]}
export type ModerationReport={id:string;matchId:string;reporter:User;target:User;reason:string;details:string;replaySha256:string|null;createdAt:number;status:string;reviewer:User|null;reviewedAt:number|null;resolution:string|null;suspensionId:string|null}
export type Suspension={id:string;target:User;reviewer:User;reportId:string;reason:string;createdAt:number;until:number|null;revokedAt:number|null;revokedBy:User|null;revokeReason:string|null}
export type WarningRecord={id:string;matchId:string;message:string;at:number}

export type TeamRole='OWNER'|'OFFICER'|'MEMBER'
export type Team={id:string;name:string;tag:string;description:string;createdAt:number;members:{user:User;role:TeamRole;joinedAt:number}[]}
export type TeamDetail={team:Team;applications:{teamId:string;user:User;at:number;message:string}[];myApplication:boolean}
export type BracketSlot={id:number;round:number;first:string|null;second:string|null;state:'BLOCKED'|'READY'|'ASSIGNED'|'BYE'|'DECIDED';checkedIn:string[];matchId:string|null;attempts:string[];winner:string|null;ruling:{winner:string;source:'PLAYED'|'FORFEIT';operator:User;reason:string;at:number}|null}
export type Tournament={id:string;name:string;gameId:string;description:string;capacity:number;organizer:User;createdAt:number;state:'REGISTRATION'|'RUNNING'|'FINISHED'|'CANCELLED';entrants:{user:User;joinedAt:number}[];slots:BracketSlot[];champion:string|null;cancellationReason:string|null}
export type OperatorRole='MODERATOR'|'EVENT_MANAGER'|'ANALYST'
export type OperatorAccess={root:boolean;roles:OperatorRole[];legacyModeration:boolean}
export type RoleGrant={user:User;role:OperatorRole;grantedBy:User;at:number}
export type OperationEvent={id:string;actor:User;action:string;subject:string;reason:string|null;at:number}
export type OperationOverview={signedIn:number;rooms:number;runningMatches:number;queued:number;teams:number;tournaments:number;pendingReports:number;activeSuspensions:number;persistent:boolean;storage?:StorageMetrics}

export type OperatorSession={user:User;expiresAt:number;roomId:string|null;queued:boolean}
export type OperatorRoom={id:string;name:string;gameId:string;visibility:string;state:string;host:string;members:number;capacity:number}

export type StorageMetrics={mode:string;cachedVersion:number;transactionAttempts:number;rowCommits:number;retries:number;cacheHits:number;fullLoads:number;deltaLoads:number;changedRows:number;projectedReads:number;scopedRoomWrites?:number;scopedRelayWrites?:number;leaseReads?:number;scopedSnapshots?:number;snapshotFallbacks?:number;scopedAdmissions?:number;scopedQueueWrites?:number;activityFallbacks?:number;scopedMatchAssignments?:number;maintenanceRuns?:number;maintenanceSkips?:number;scopedAllocations?:number;scopedRenewals?:number;reclaimedAllocations?:number;scopedDeviceDisconnects?:number;scopedDeviceEnrollments?:number}
