package com.battleex.platform;

import java.util.*;

import com.battleex.operations.Operations;

import com.battleex.moderation.Moderation;

import com.battleex.community.Tournaments;

import com.battleex.community.Teams;

import com.battleex.competition.MatchArchive;

import com.battleex.network.NetworkAuthority;
import com.battleex.network.RelayDirectory;
import java.util.Optional;
import com.battleex.competition.Competition;
import com.battleex.room.RoomDirectory;
import java.util.UUID;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.SerializationFeature;
import com.mongodb.*;
import com.mongodb.client.model.UpdateOptions;
import com.mongodb.reactivestreams.client.*;
import org.bson.Document;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.DisposableBean;
import org.springframework.beans.factory.ObjectProvider;
import org.springframework.beans.factory.SmartInitializingSingleton;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;
import reactor.core.publisher.Mono;
import reactor.core.publisher.Flux;
import reactor.core.scheduler.Scheduler;
import reactor.util.retry.Retry;

import java.time.Duration;
import java.util.Objects;
import java.util.Set;
import java.util.concurrent.Callable;
import java.util.concurrent.TimeoutException;
import static com.mongodb.client.model.Filters.*;
import static com.mongodb.client.model.Updates.*;

/**
 * Development active/active authority: a versioned MongoDB aggregate with
 * optimistic compare-and-set. No process-local state is trusted between calls.
 * This is a consistency baseline, not a sharded or high-throughput design.
 */
@Component
public final class ClusterAuthority implements SmartInitializingSingleton, DisposableBean {
    private static final Logger LOG=LoggerFactory.getLogger(ClusterAuthority.class);
    private static final String ID="battle-authority-v1";
    private static final int SCHEMA=1;
    private static final Duration IO_TIMEOUT=Duration.ofSeconds(4);
    public static final class Unavailable extends RuntimeException {
        public Unavailable(){super("shared authority unavailable; retry later");}
    }
    private static final class Conflict extends RuntimeException {}
    public record StorageMetrics(String mode,long cachedVersion,long transactionAttempts,long rowCommits,long retries,long cacheHits,long fullLoads,long deltaLoads,long changedRows,long projectedReads,long scopedRoomWrites,long scopedRelayWrites,long leaseReads,long scopedSnapshots,long snapshotFallbacks,long scopedAdmissions,long scopedQueueWrites,long activityFallbacks,long scopedMatchAssignments,long maintenanceRuns,long maintenanceSkips,long scopedAllocations,long scopedRenewals,long reclaimedAllocations,long scopedDeviceDisconnects,long scopedDeviceEnrollments) {}
    public StorageMetrics storageMetrics(){return split==null?new StorageMetrics(enabled?"mongo":"memory",0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0):split.metrics();}
    public Mono<MatchArchive.Detail> matchDetail(Platform p,String token,UUID id,Scheduler worker){return splitMode&&ready?split.reads.matchDetail(token,id):execute(()->p.matchDetail(token,id),worker);}
    public Mono<List<MatchArchive.Live>> liveMatches(Platform p,String token,Scheduler worker){return splitMode&&ready?split.reads.liveMatches(token):execute(()->p.liveMatches(token),worker);}
    public Mono<Moderation.Page<Moderation.Report>> ownReports(Platform p,String token,int offset,int limit,Scheduler worker){return splitMode&&ready?split.reads.ownReports(token,offset,limit):execute(()->p.ownReports(token,offset,limit),worker);}
    public Mono<List<Moderation.Warning>> warnings(Platform p,String token,Scheduler worker){return splitMode&&ready?split.reads.warnings(token):execute(()->p.warnings(token),worker);}
    public Mono<Moderation.Page<Moderation.Report>> reviewReports(Platform p,String token,String key,Moderation.Status status,int offset,int limit,Scheduler worker){return splitMode&&ready?split.reads.reviewReports(token,key,status,offset,limit):execute(()->p.reviewReports(token,key,status,offset,limit),worker);}
    public Mono<Moderation.Page<Moderation.Suspension>> suspensions(Platform p,String token,String key,int offset,int limit,Scheduler worker){return splitMode&&ready?split.reads.suspensions(token,key,offset,limit):execute(()->p.suspensions(token,key,offset,limit),worker);}
    public Mono<Operations.Access> operatorAccess(Platform p,String token,String key,Scheduler worker){return splitMode&&ready?split.reads.operatorAccess(token,key):execute(()->p.operatorAccess(token,key),worker);}
    public Mono<Operations.Overview> overview(Platform p,String token,String key,Scheduler worker){return splitMode&&ready?split.reads.overview(token,key):execute(()->p.overview(token,key),worker);}
    public Mono<List<Operations.Grant>> operatorRoles(Platform p,String token,String key,Scheduler worker){return splitMode&&ready?split.reads.operatorRoles(token,key):execute(()->p.operatorRoles(token,key),worker);}
    public Mono<Teams.Page<Operations.Event>> operatorAudit(Platform p,String token,String key,int offset,int limit,Scheduler worker){return splitMode&&ready?split.reads.operatorAudit(token,key,offset,limit):execute(()->p.operatorAudit(token,key,offset,limit),worker);}
    public Mono<Teams.Page<Operations.RoomRow>> operatorRooms(Platform p,String token,String key,int offset,int limit,Scheduler worker){return splitMode&&ready?split.reads.operatorRooms(token,key,offset,limit):execute(()->p.operatorRooms(token,key,offset,limit),worker);}
    public Mono<Teams.Page<Operations.SessionRow>> operatorSessions(Platform p,String token,String key,int offset,int limit,Scheduler worker){return splitMode&&ready?split.reads.operatorSessions(token,key,offset,limit):execute(()->p.operatorSessions(token,key,offset,limit),worker);}
    public Mono<Teams.Page<Teams.Team>> teams(Platform p,String token,String search,int offset,int limit,Scheduler worker){return splitMode&&ready?split.reads.teams(token,search,offset,limit):execute(()->p.teams(token,search,offset,limit),worker);}
    public Mono<Optional<Teams.Team>> myTeam(Platform p,String token,Scheduler worker){return splitMode&&ready?split.reads.myTeam(token):execute(()->Optional.ofNullable(p.myTeam(token)),worker);}
    public Mono<Teams.Detail> teamDetail(Platform p,String token,UUID id,Scheduler worker){return splitMode&&ready?split.reads.teamDetail(token,id):execute(()->p.teamDetail(token,id),worker);}
    public Mono<Tournaments.Event> event(Platform p,String token,UUID id,Scheduler worker){return splitMode&&ready?split.reads.event(token,id):execute(()->p.event(token,id),worker);}
    public Mono<Teams.Page<Tournaments.Event>> events(Platform p,String token,int offset,int limit,Scheduler worker){return splitMode&&ready?split.reads.events(token,offset,limit):execute(()->p.events(token,offset,limit),worker);}
    public Mono<Platform.Lobby> lobby(Platform p,String token,boolean compact,Scheduler worker){return splitMode&&ready?split.lobby(token,compact):execute(()->p.lobby(token,compact),worker);}
    public Mono<com.battleex.room.RoomDirectory.PublicPage> publicRooms(Platform p,String token,com.battleex.room.RoomDirectory.PublicQuery query,Scheduler worker){
        return splitMode&&ready?split.publicRooms(token,query):execute(()->p.publicRooms(token,query),worker);
    }
    public Mono<Competition.History> history(Platform p,String token,int offset,int limit,Scheduler worker){return splitMode&&ready?split.history(token,offset,limit):execute(()->p.matchHistory(token,offset,limit),worker);}
    public Mono<Competition.Leaderboard> leaderboard(Platform p,String token,String game,int offset,int limit,Scheduler worker){return splitMode&&ready?split.leaderboard(token,game,offset,limit):execute(()->p.leaderboard(token,game,offset,limit),worker);}
    public Mono<RoomDirectory.RoomView> roomCreate(Platform p,String token,String name,String game,int capacity,RoomDirectory.Visibility visibility,Scheduler worker){
        if(!splitMode||!ready)return execute(()->p.create(token,name,game,capacity,visibility),worker);
        return split.roomCreate(token,name,game,capacity,visibility).flatMap(result->result.isPresent()?Mono.just(result.get()):execute(()->p.create(token,name,game,capacity,visibility),worker));
    }
    public Mono<RoomDirectory.RoomView> roomJoin(Platform p,String token,UUID id,String invite,Scheduler worker){
        if(!splitMode||!ready)return execute(()->p.join(token,id,invite),worker);
        return split.roomJoin(token,id,invite).flatMap(result->result.isPresent()?Mono.just(result.get()):execute(()->p.join(token,id,invite),worker));
    }
    public Mono<Void> workerTick(Platform p,Set<String> partitions,Scheduler worker){
        // Spring obtains the reactive scheduled publisher at startup, so
        // resolve the ready split authority at each subscription.
        return Mono.defer(()->{
            if(splitMode&&ready&&p.workerMatchingEnabled())
                return split.workerTick(partitions,worker,()->execute(()->{p.sweep();return Boolean.TRUE;},worker).then());
            return execute(()->{p.workerTick(partitions);return Boolean.TRUE;},worker).then();
        });
    }
    public Mono<Competition.View> queueWrite(Platform p,String token,String game,Competition.Mode mode,String region,boolean cancel,Scheduler worker){
        Callable<Competition.View> legacy=()->cancel?p.cancelQueue(token):p.enqueue(token,game,mode,region);
        if(!splitMode||!ready||!p.workerMatchingEnabled())return execute(legacy,worker);
        return split.queueWrite(token,game,mode,region,cancel).flatMap(result->result.isPresent()?Mono.just(result.get()):execute(legacy,worker));
    }
    public Mono<RoomDirectory.RoomView> roomReady(Platform p,String token,UUID id,boolean ready,Scheduler worker){
        return splitMode&&this.ready?split.roomMutation(token,id,ready,null,false):execute(()->p.ready(token,id,ready),worker);
    }
    public Mono<RoomDirectory.RoomView> roomBuild(Platform p,String token,UUID id,RoomDirectory.GameBuild build,Scheduler worker){
        return splitMode&&ready?split.roomMutation(token,id,null,build,true):execute(()->p.reportGameBuild(token,id,build),worker);
    }
    public Mono<Platform.User> authenticatedUser(Platform p,String token,Scheduler worker){
        return splitMode&&ready?split.authenticatedUser(token):execute(()->p.authenticate(token),worker);
    }
    public Mono<Optional<RelayDirectory.Limits>> relayHeartbeat(NetworkAuthority n,String secret,RelayDirectory.Heartbeat h,Scheduler worker){
        return splitMode&&ready?split.relayHeartbeat(secret,h):execute(()->Optional.ofNullable(n.heartbeat(secret,h)),worker);
    }
    public Mono<Boolean> relayAuthorize(NetworkAuthority n,String secret,String instance,NetworkAuthority.Lease lease,Scheduler worker){
        return splitMode&&ready?split.relayAuthorize(secret,instance,lease):execute(()->n.authorize(secret,instance,lease),worker);
    }
    public Mono<List<RelayDirectory.PublicStatus>> relayStatus(NetworkAuthority n,String token,Scheduler worker){
        return splitMode&&ready?split.relayStatus(token):execute(()->n.relayStatus(token),worker);
    }
    public Mono<NetworkAuthority.Enrollment> enrollDevice(NetworkAuthority n,String token,NetworkAuthority.DeviceRequest req,Scheduler worker){
        return splitMode&&ready?split.enrollDevice(token,req,worker):execute(()->n.enroll(token,req),worker);
    }
    public Mono<Void> disconnectDevice(NetworkAuthority n,String token,Scheduler worker){
        return splitMode&&ready?split.disconnectDevice(token):execute(()->{n.disconnect(token);return true;},worker).then();
    }
    public Mono<RelayDirectory.History> relayHistory(NetworkAuthority n,String token,String node,Scheduler worker){
        return splitMode&&ready?split.relayHistory(token,node):execute(()->n.relayHistory(token,node),worker);
    }
    public Mono<Void> reclaimNetworks(){return Mono.defer(()->splitMode&&ready?split.reclaimNetworks():Mono.empty());}
    public Mono<Optional<NetworkAuthority.SignedSnapshot>> fastSnapshot(String token,String nonce,java.util.Map<String,Integer> measurements,Scheduler worker){
        return splitMode&&ready?split.fastSnapshot(token,nonce,measurements,worker):Mono.just(Optional.empty());
    }
    public record Snapshot(Platform.StateDump platform, NetworkAuthority.StateDump network) {}
    private record Attempt<T>(long version,String oldPayload,String payload,T result) {}

    private final ObjectProvider<Platform> platforms;
    private final ObjectProvider<NetworkAuthority> networks;
    private final ObjectMapper json;
    private final boolean enabled;
    private final boolean splitMode,migrate;
    private final MongoDatabase database;
    private SplitAuthority split;
    private final MongoClient client;
    private final MongoCollection<Document> collection;
    private String fingerprint;
    private volatile boolean ready;

    public ClusterAuthority(ObjectProvider<Platform> platforms,ObjectProvider<NetworkAuthority> networks,
            ObjectMapper mapper,@Value("${battle.state-mode:memory}") String mode,
            @Value("${battle.mongo-uri:}") String uri,@Value("${battle.mongo-db:battle_ex}") String database,
            @Value("${battle.mongo-migrate-legacy:false}") boolean migrate){
        this.platforms=platforms;this.networks=networks;
        json=mapper.copy().enable(SerializationFeature.ORDER_MAP_ENTRIES_BY_KEYS);
        if(!Set.of("memory","mongo","mongo-split").contains(mode))throw new IllegalArgumentException("state mode must be memory, mongo or mongo-split");
        splitMode=mode.equals("mongo-split");enabled=!mode.equals("memory");this.migrate=migrate;
        if(migrate&&!splitMode)throw new IllegalArgumentException("legacy migration requires mongo-split");
        if(!enabled){client=null;collection=null;this.database=null;return;}
        if(uri.isBlank()||!database.matches("[a-zA-Z0-9_-]+"))
            throw new IllegalArgumentException("MongoDB account storage is required for shared authority");
        client=MongoClients.create(new ConnectionString(uri));
        this.database=client.getDatabase(database);
        collection=this.database.getCollection("authority_state")
                .withReadPreference(ReadPreference.primary()).withReadConcern(ReadConcern.MAJORITY)
                .withWriteConcern(WriteConcern.MAJORITY);
    }
    public boolean enabled(){return enabled;}
    public boolean splitMode(){return splitMode;}
    public Flux<Long> notifications(UUID user){return split==null?Flux.never():split.notifications(user);}

    @Override public void afterSingletonsInstantiated(){
        if(!enabled)return;
        Platform platform=platforms.getObject();NetworkAuthority network=networks.getObject();
        fingerprint=network.configurationFingerprint()+platform.competitionFingerprint();
        if(splitMode){split=new SplitAuthority(client,database,platform,network,json,fingerprint,migrate);split.initialize();ready=true;LOG.info("Split MongoDB authority enabled (schema 6)");return;}
        String payload;
        synchronized(platform){payload=encode(platform,network);}
        // Startup only. An existing authority must match the exact schema and
        // network configuration; never silently initialize/overwrite it.
        Mono.from(collection.updateOne(eq("_id",ID),combine(setOnInsert("schema",SCHEMA),
                setOnInsert("configuration",fingerprint),setOnInsert("version",0L),
                setOnInsert("payload",payload)),new UpdateOptions().upsert(true)))
                .onErrorResume(MongoWriteException.class,e->e.getError().getCategory()==ErrorCategory.DUPLICATE_KEY
                        ?Mono.empty():Mono.error(e)).block(Duration.ofSeconds(30));
        var current=read().block(Duration.ofSeconds(30));
        if(current==null)throw new IllegalStateException("shared authority missing");
        try{validate(current);}
        catch(Unavailable e){throw new IllegalStateException("shared authority schema or network configuration mismatch");}
        synchronized(platform){restore(current.getString("payload"),platform,network);}
        ready=true;
        LOG.info("Shared MongoDB authority enabled (schema {})",SCHEMA);
    }

    public <T> Mono<T> execute(Callable<T> task,Scheduler worker){
        if(!enabled)return Mono.fromCallable(task).subscribeOn(worker);
        if(splitMode)return Mono.defer(()->ready?split.execute(task,worker):Mono.error(new Unavailable()));
        return Mono.defer(()->{
            if(!ready)return Mono.error(new Unavailable());
            return read().flatMap(doc->Mono.fromCallable(()->apply(doc,task)).subscribeOn(worker))
                    .flatMap(attempt->{
                        if(attempt.oldPayload().equals(attempt.payload()))
                            return Mono.justOrEmpty(attempt.result());
                        // Return the result only once the exact version has been
                        // committed. No replay on unknown write outcomes.
                        return Mono.from(collection.updateOne(and(eq("_id",ID),eq("schema",SCHEMA),
                                        eq("configuration",fingerprint),eq("version",attempt.version())),
                                combine(set("payload",attempt.payload()),inc("version",1L))))
                                .timeout(IO_TIMEOUT)
                                .flatMap(write->write.getMatchedCount()==1
                                        ?Mono.justOrEmpty(attempt.result()):Mono.error(new Conflict()));
                    });
        }).retryWhen(Retry.backoff(16,Duration.ofMillis(4)).maxBackoff(Duration.ofMillis(80))
                .filter(Conflict.class::isInstance).onRetryExhaustedThrow((spec,signal)->new Unavailable()))
                .onErrorMap(MongoException.class,e->new Unavailable())
                .onErrorMap(TimeoutException.class,e->new Unavailable());
    }

    private Mono<Document> read(){
        return Mono.from(collection.find(eq("_id",ID)).first()).timeout(IO_TIMEOUT)
                .switchIfEmpty(Mono.error(new Unavailable()));
    }
    private void validate(Document doc){
        if(!Objects.equals(doc.getInteger("schema"),SCHEMA)||
                !Objects.equals(doc.getString("configuration"),fingerprint)||
                !(doc.get("version") instanceof Long)||doc.getString("payload")==null)
            throw new Unavailable();
    }
    private <T> Attempt<T> apply(Document doc,Callable<T> task)throws Exception{
        validate(doc);
        Platform platform=platforms.getObject();NetworkAuthority network=networks.getObject();
        synchronized(platform){
            // The lock only protects import/execute/export within this JVM.
            // Other instances are coordinated by the database version CAS.
            String before=doc.getString("payload");
            restore(before,platform,network);
            T result=task.call();
            String after=encode(platform,network);
            return new Attempt<>(doc.getLong("version"),before,after,result);
        }
    }
    private String encode(Platform p,NetworkAuthority n){
        try{return json.writeValueAsString(new Snapshot(p.exportState(),n.exportState()));}
        catch(Exception e){throw new Unavailable();}
    }
    private void restore(String payload,Platform p,NetworkAuthority n){
        try{
            Snapshot s=json.readValue(payload,Snapshot.class);
            p.importState(s.platform());
            n.importState(s.network());
        }catch(Exception e){throw new Unavailable();}
    }
    public Mono<Boolean> readiness(){
        if(!enabled)return Mono.just(true);
        return Mono.defer(()->{
            if(!ready)return Mono.just(false);
            if(splitMode)return split.readiness();
            return read().map(doc->{validate(doc);return true;}).onErrorReturn(false);
        });
    }
    @Override public void destroy(){ready=false;if(split!=null)split.close();if(client!=null)client.close();}
}
