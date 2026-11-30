package com.battleex.platform;

import java.util.*;

import com.battleex.operations.Operations;

import com.battleex.moderation.Moderation;

import com.battleex.community.Tournaments;

import com.battleex.community.Teams;

import com.battleex.competition.MatchArchive;

import org.springframework.beans.factory.DisposableBean;
import org.springframework.stereotype.Component;
import reactor.core.publisher.Mono;
import reactor.core.publisher.Flux;
import reactor.core.scheduler.Scheduler;
import reactor.core.scheduler.Schedulers;

import java.util.concurrent.Callable;

/**
 * Keep CPU-heavy password hashing and the existing synchronized room/signing
 * authority off Reactor Netty event loops. MongoDB I/O stays reactive.
 * Bounded queues provide operational backpressure, not account/room quotas.
 */
@Component
public final class ReactiveWork implements DisposableBean {
    private final ClusterAuthority cluster;
    public ReactiveWork(ClusterAuthority cluster){this.cluster=cluster;}
    private final Scheduler state = Schedulers.newBoundedElastic(4, 2048, "battle-state");
    private final Scheduler password = Schedulers.newBoundedElastic(
            Math.max(2, Math.min(8, Runtime.getRuntime().availableProcessors())), 256, "battle-password");

    public ClusterAuthority.StorageMetrics storageMetrics(){return cluster.storageMetrics();}
    public Mono<MatchArchive.Detail> matchDetail(Platform p,String token,UUID id){return cluster.matchDetail(p,token,id,state);}
    public Mono<List<MatchArchive.Live>> liveMatches(Platform p,String token){return cluster.liveMatches(p,token,state);}
    public Mono<Moderation.Page<Moderation.Report>> ownReports(Platform p,String token,int offset,int limit){return cluster.ownReports(p,token,offset,limit,state);}
    public Mono<List<Moderation.Warning>> warnings(Platform p,String token){return cluster.warnings(p,token,state);}
    public Mono<Moderation.Page<Moderation.Report>> reviewReports(Platform p,String token,String key,Moderation.Status status,int offset,int limit){return cluster.reviewReports(p,token,key,status,offset,limit,state);}
    public Mono<Moderation.Page<Moderation.Suspension>> suspensions(Platform p,String token,String key,int offset,int limit){return cluster.suspensions(p,token,key,offset,limit,state);}
    public Mono<Operations.Access> operatorAccess(Platform p,String token,String key){return cluster.operatorAccess(p,token,key,state);}
    public Mono<Operations.Overview> overview(Platform p,String token,String key){return cluster.overview(p,token,key,state);}
    public Mono<List<Operations.Grant>> operatorRoles(Platform p,String token,String key){return cluster.operatorRoles(p,token,key,state);}
    public Mono<Teams.Page<Operations.Event>> operatorAudit(Platform p,String token,String key,int offset,int limit){return cluster.operatorAudit(p,token,key,offset,limit,state);}
    public Mono<Teams.Page<Operations.RoomRow>> operatorRooms(Platform p,String token,String key,int offset,int limit){return cluster.operatorRooms(p,token,key,offset,limit,state);}
    public Mono<Teams.Page<Operations.SessionRow>> operatorSessions(Platform p,String token,String key,int offset,int limit){return cluster.operatorSessions(p,token,key,offset,limit,state);}
    public Mono<Teams.Page<Teams.Team>> teams(Platform p,String token,String search,int offset,int limit){return cluster.teams(p,token,search,offset,limit,state);}
    public Mono<Optional<Teams.Team>> myTeam(Platform p,String token){return cluster.myTeam(p,token,state);}
    public Mono<Teams.Detail> teamDetail(Platform p,String token,UUID id){return cluster.teamDetail(p,token,id,state);}
    public Mono<Tournaments.Event> event(Platform p,String token,UUID id){return cluster.event(p,token,id,state);}
    public Mono<Teams.Page<Tournaments.Event>> events(Platform p,String token,int offset,int limit){return cluster.events(p,token,offset,limit,state);}
    public Mono<Platform.Lobby> lobby(Platform p,String token,boolean compact){return cluster.lobby(p,token,compact,state);}
    public Mono<com.battleex.room.RoomDirectory.PublicPage> publicRooms(Platform p,String token,com.battleex.room.RoomDirectory.PublicQuery query){return cluster.publicRooms(p,token,query,state);}
    public Mono<com.battleex.competition.Competition.History> history(Platform p,String token,int offset,int limit){return cluster.history(p,token,offset,limit,state);}
    public Mono<com.battleex.competition.Competition.Leaderboard> leaderboard(Platform p,String token,String game,int offset,int limit){return cluster.leaderboard(p,token,game,offset,limit,state);}
    public Mono<com.battleex.room.RoomDirectory.RoomView> roomCreate(Platform p,String token,String name,String game,int capacity,com.battleex.room.RoomDirectory.Visibility visibility){return cluster.roomCreate(p,token,name,game,capacity,visibility,state);}
    public Mono<com.battleex.room.RoomDirectory.RoomView> roomJoin(Platform p,String token,UUID id,String invite){return cluster.roomJoin(p,token,id,invite,state);}
    public Mono<Void> workerTick(Platform p,Set<String> partitions){return cluster.workerTick(p,partitions,state);}
    public Mono<com.battleex.competition.Competition.View> queueWrite(Platform p,String token,String game,com.battleex.competition.Competition.Mode mode,String region,boolean cancel){return cluster.queueWrite(p,token,game,mode,region,cancel,state);}
    public Mono<com.battleex.room.RoomDirectory.RoomView> roomReady(Platform p,String token,java.util.UUID id,boolean value){return cluster.roomReady(p,token,id,value,state);}
    public Mono<com.battleex.room.RoomDirectory.RoomView> roomBuild(Platform p,String token,java.util.UUID id,com.battleex.room.RoomDirectory.GameBuild build){return cluster.roomBuild(p,token,id,build,state);}
    public Mono<java.util.Optional<com.battleex.network.RelayDirectory.Limits>> relayHeartbeat(com.battleex.network.NetworkAuthority n,String secret,com.battleex.network.RelayDirectory.Heartbeat h){return cluster.relayHeartbeat(n,secret,h,state);}
    public Mono<Boolean> relayAuthorize(com.battleex.network.NetworkAuthority n,String secret,String instance,com.battleex.network.NetworkAuthority.Lease lease){return cluster.relayAuthorize(n,secret,instance,lease,state);}
    public Mono<List<com.battleex.network.RelayDirectory.PublicStatus>> relayStatus(com.battleex.network.NetworkAuthority n,String token){return cluster.relayStatus(n,token,state);}
    public Mono<com.battleex.network.NetworkAuthority.Enrollment> enrollDevice(com.battleex.network.NetworkAuthority n,String token,com.battleex.network.NetworkAuthority.DeviceRequest req){return cluster.enrollDevice(n,token,req,state);}
    public Mono<Void> disconnectDevice(com.battleex.network.NetworkAuthority n,String token){return cluster.disconnectDevice(n,token,state);}
    public Mono<com.battleex.network.RelayDirectory.History> relayHistory(com.battleex.network.NetworkAuthority n,String token,String node){return cluster.relayHistory(n,token,node,state);}
    public Mono<Platform.User> authenticatedUser(Platform p,String token){return cluster.authenticatedUser(p,token,state);}
    public Mono<java.util.Optional<com.battleex.network.NetworkAuthority.SignedSnapshot>> fastSnapshot(String token,String nonce,java.util.Map<String,Integer> measurements){return cluster.fastSnapshot(token,nonce,measurements,state);}
    public Mono<Void> reclaimNetworks(){return cluster.reclaimNetworks();}
    public boolean persistent(){return cluster.enabled();}
    public Flux<Long> lobbyTicks(java.util.UUID user){return cluster.splitMode()?Flux.merge(Flux.just(0L),cluster.notifications(user),Flux.interval(java.time.Duration.ofSeconds(5))):Flux.interval(java.time.Duration.ZERO,java.time.Duration.ofSeconds(1));}

    public <T> Mono<T> state(Callable<T> task) {
        return cluster.execute(task,state);
    }

    public Mono<Void> stateRun(Runnable task) {
        return state(()->{task.run();return Boolean.TRUE;}).then();
    }

    public <T> Mono<T> password(Callable<T> task) {
        return Mono.fromCallable(task).subscribeOn(password);
    }

    @Override public void destroy() {
        state.dispose();
        password.dispose();
    }
}
