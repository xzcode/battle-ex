package com.battleex.platform;

import com.battleex.network.NetworkAuthority;
import com.battleex.network.RelayDirectory;
import com.battleex.room.RoomDirectory;
import com.mongodb.client.model.Aggregates;
import com.mongodb.client.model.Accumulators;
import com.mongodb.client.model.Updates;
import com.mongodb.client.model.ReplaceOptions;
import com.mongodb.reactivestreams.client.ClientSession;
import org.bson.Document;
import org.bson.conversions.Bson;
import reactor.core.publisher.Flux;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Scheduler;
import java.time.Instant;
import java.util.*;

import static com.mongodb.client.model.Filters.*;

/** Scoped allocation/renewal. No global authority write or mutable domain restore. */
final class SplitNetworkWrites {
    private static final int BLOCK=256, RECLAIM_BATCH=32;
    private final SplitAuthority store;
    private final NetworkAuthority network;
    SplitNetworkWrites(SplitAuthority store,NetworkAuthority network){this.store=store;this.network=network;}

    record Issued(NetworkAuthority.SignedSnapshot snapshot,boolean changed,boolean allocated){}
    private record RelayView(Map<String,Long> generations,Map<String,RelayDirectory.Live> live,Map<String,RelayDirectory.Sample> probes){}

    private Mono<RelayView> relays(ClientSession s,List<NetworkAuthority.Device> active,NetworkAuthority.Device actor,RelayDirectory.Sample sample){
        return Flux.from(store.col("relay_generations").find(s)).collectMap(d->d.getString("_id"),d->store.value(d,Long.class))
            .flatMap(generations->Flux.from(store.col("relay_nodes").find(s)).collectMap(d->d.getString("_id"),d->store.value(d,RelayDirectory.Live.class))
                .flatMap(live->Flux.from(store.col("relay_samples").find(s,in("_id",active.stream().map(NetworkAuthority.Device::session).toList())))
                    .collectMap(d->d.getString("_id"),d->store.value(d,RelayDirectory.Sample.class))
                    .map(probes->{if(sample!=null)probes.put(actor.session(),sample);return new RelayView(generations,live,probes);})));
    }

    Mono<List<RelayDirectory.PublicStatus>> status(ClientSession s){
        long now=Instant.now().getEpochSecond();
        return Flux.from(store.col("relay_nodes").find(s))
            .collectMap(d->d.getString("_id"),d->store.value(d,RelayDirectory.Live.class))
            .flatMap(live->reservations(s,null,now).map(reserved->network.storedRelayStatus(live,now,reserved)));
    }

    private Mono<Map<String,Integer>> reservations(ClientSession s,String except,long now){
        if(!network.capacityReservations())return Mono.just(Map.of());
        // Only live allocations for existing rooms count. A concurrent
        // departure can reduce demand; all increases fence the selected relay.
        var pipeline=List.of(
            Aggregates.match(and(except==null?exists("_id"):ne("_id",except),gt("data.leaseExpiry",now),gt("data.reservedConnections",0))),
            Aggregates.lookup("rooms","_id","data.view.networkId","room"),
            Aggregates.match(exists("room.0",true)),
            Aggregates.group("$data.relayNode",Accumulators.sum("reserved","$data.reservedConnections")));
        return Flux.from(store.col("network_allocations").aggregate(s,pipeline))
            .collectMap(d->d.getString("_id"),d->Math.toIntExact(((Number)d.get("reserved")).longValue()));
    }

    /** Probe disjoint 256-slot address blocks; the unique subnet index arbitrates races. */
    private Mono<Integer> allocate(ClientSession s,UUID id,long now){
        int pool=network.subnetPoolSize(),blocks=(pool+BLOCK-1)/BLOCK;
        int first=Math.floorMod(id.hashCode(),blocks);
        return Flux.range(0,blocks).concatMap(n->{
            int block=(first+n)%blocks,base=block*BLOCK,size=Math.min(BLOCK,pool-base);
            List<String> slots=java.util.stream.IntStream.range(base,base+size).mapToObj(Integer::toString).toList();
            return Flux.from(store.col("network_allocations").find(s,and(gte("data.subnet",base),lt("data.subnet",base+size)))
                    .projection(new Document("data.subnet",1)))
                .map(d->((Number)d.get("data",Document.class).get("subnet")).intValue()).collectList()
                .flatMap(used->Flux.from(store.col("network_quarantine").find(s,and(in("_id",slots),gt("data",now))))
                    .map(d->Integer.parseInt(d.getString("_id"))).collectList().flatMap(blocked->{
                        Set<Integer> unavailable=new HashSet<>(used);unavailable.addAll(blocked);
                        int offset=Math.floorMod(id.hashCode()>>>8,size);
                        for(int i=0;i<size;i++){int slot=base+(offset+i)%size;if(!unavailable.contains(slot))return Mono.just(slot);}
                        return Mono.empty();
                    }));
        }).next().switchIfEmpty(Mono.error(new IllegalStateException("IPv4 room address pool exhausted")));
    }

    /** Authenticate and claim both keys without reconstructing platform state. */
    Mono<NetworkAuthority.Enrollment> enroll(String token,NetworkAuthority.DeviceRequest req,Scheduler worker){
        if(!network.enabled())return Mono.error(new IllegalStateException("room networking is not configured"));
        return store.scoped(store.transaction(s->store.metadata(s).then(store.session(s,token)).flatMap(actor->
            Mono.fromRunnable(()->network.validateEnrollmentProof(actor.digest(),req)).subscribeOn(worker)
                .then(Mono.defer(()->{
                    String id=actor.user().id().toString();
                    long now=Instant.now().getEpochSecond();
                    return store.optionalValue(s,"network_devices",id,NetworkAuthority.Device.class).flatMap(prior->{
                        network.validateEnrollmentReplacement(actor.digest(),req,prior.orElse(null));
                        var device=new NetworkAuthority.Device(actor.user().id(),actor.digest(),req.identityKey(),req.wireguardKey(),now);
                        return Flux.from(store.col("network_devices").find(s,and(ne("_id",id),
                            in("deviceKeys",List.of(req.identityKey(),req.wireguardKey())))))
                            .map(d->store.value(d,NetworkAuthority.Device.class)).collectList()
                            .flatMap(conflicts->Flux.fromIterable(conflicts).concatMap(other->
                                releaseStaleClaim(s,other)).then())
                            // Fence the authenticated session against logout, replacement
                            // and moderation; duplicate key errors retry the full snapshot.
                            .then(Mono.defer(()->Mono.from(store.col("sessions").updateOne(s,and(eq("_id",id),
                                eq("data.digest",actor.digest()),gt("expiresEpoch",Instant.now().toEpochMilli())),
                                Updates.inc("activityFence",1L)))))
                            .flatMap(r->r.getMatchedCount()==1?Mono.empty():Mono.error(new SplitAuthority.Conflict()))
                            .then(Mono.from(store.col("network_devices").replaceOne(s,eq("_id",id),
                                store.deviceRow(id,device),new ReplaceOptions().upsert(true))))
                            .thenReturn(network.enrolled(req));
                    });
                })))));
    }

    private Mono<Void> releaseStaleClaim(ClientSession s,NetworkAuthority.Device other){
        String id=other.userId().toString();
        // Session digests cannot become current again. The device deletion
        // itself conflicts with concurrent re-enrollment by its owner.
        return store.optionalValue(s,"sessions",id,Platform.Session.class).flatMap(session->{
            if(session.isPresent()&&session.get().digest().equals(other.session())&&
                    session.get().expiresAt().isAfter(Instant.now()))
                return Mono.error(new SecurityException("device key already belongs to another session"));
            return Mono.from(store.col("network_devices").deleteOne(s,and(eq("_id",id),eq("data.session",other.session()))))
                .flatMap(r->r.getDeletedCount()==1?Mono.empty():Mono.error(new SplitAuthority.Conflict()));
        });
    }

    Mono<Issued> issue(String token,String nonce,Map<String,Integer> measurements,Scheduler worker){
        return Mono.defer(()->{
            network.validateSnapshotNonce(nonce);
            return store.scoped(store.transaction(s->store.metadata(s).then(store.session(s,token)).flatMap(actor->{
                String id=actor.user().id().toString();
                long now=Instant.now().getEpochSecond();
                return store.optionalValue(s,"network_devices",id,NetworkAuthority.Device.class).flatMap(found->{
                    if(found.isEmpty()||!found.get().session().equals(actor.digest()))return Mono.error(new SecurityException("enroll this device first"));
                    var prior=found.get();
                    var refreshed=new NetworkAuthority.Device(prior.userId(),prior.session(),prior.identity(),prior.wireguard(),now);
                    var sample=network.validatedProbeSample(measurements,now);
                    return Mono.from(store.col("rooms").find(s,eq("data.view.members.userId",id)).first())
                        .switchIfEmpty(Mono.error(new NetworkAuthority.NoRoom()))
                        .map(d->store.value(d,RoomDirectory.StoredRoom.class).view()).flatMap(room->{
                            String net=room.networkId().toString();
                            return store.optionalValue(s,"network_allocations",net,NetworkAuthority.RoomState.class).flatMap(allocation->
                                store.currentDevices(s,room,now).flatMap(devices->{
                                    var active=new ArrayList<>(devices.stream().filter(d->!d.userId().equals(refreshed.userId())).toList());active.add(refreshed);
                                    return relays(s,active,refreshed,sample).flatMap(relays->{
                                        var old=allocation.orElse(null);
                                        var reuse=Mono.fromCallable(()->old==null?Optional.<NetworkAuthority.SignedSnapshot>empty():
                                            network.reuseStoredSnapshot(room,old,refreshed,active,nonce,now,
                                                relays.generations().getOrDefault(old.relayNode(),0L),relays.live(),relays.probes())).subscribeOn(worker);
                                        return reuse.flatMap(stable->{
                                            if(stable.isPresent())return writeDevice(s,prior,refreshed,sample,false)
                                                .thenReturn(new Issued(stable.get(),false,false));
                                            return reservations(s,net,now).flatMap(reserved->
                                                (old==null?allocate(s,room.networkId(),now):Mono.just(old.subnet())).flatMap(subnet->
                                                    store.optionalValue(s,"network_revisions",net,Long.class).flatMap(revision->
                                                        Mono.fromCallable(()->network.planStoredSnapshot(room,old,refreshed,active,nonce,now,subnet,
                                                            Math.max(revision.orElse(0L),old==null?0L:old.revision()),relays.generations(),relays.live(),relays.probes(),reserved))
                                                            .subscribeOn(worker).flatMap(plan->commit(s,room,old,plan,relays,prior,refreshed,sample)))));
                                        });
                                    });
                                }));
                        });
                });
            })));
        });
    }
    private Mono<Void> writeDevice(ClientSession s,NetworkAuthority.Device prior,NetworkAuthority.Device refreshed,RelayDirectory.Sample sample,boolean fence){
        String id=prior.userId().toString();
        Mono<Void> write=Mono.empty();
        if(fence||!prior.equals(refreshed)){
            Document row=store.entityRow(id,refreshed);
            var update=fence?Updates.combine(Updates.set("data",row.get("data")),Updates.inc("issuanceFence",1L)):Updates.set("data",row.get("data"));
            write=Mono.from(store.col("network_devices").updateOne(s,and(eq("_id",id),eq("data.session",prior.session())),update))
                .flatMap(r->r.getMatchedCount()==1?Mono.empty():Mono.error(new SplitAuthority.Conflict()));
        }
        if(sample!=null)write=write.then(Mono.from(store.col("relay_samples").replaceOne(s,eq("_id",prior.session()),
            store.entityRow(prior.session(),sample),new ReplaceOptions().upsert(true))).then());
        return write;
    }

    private Mono<Issued> commit(ClientSession s,RoomDirectory.RoomView room,NetworkAuthority.RoomState old,NetworkAuthority.AllocationPlan plan,
            RelayView relays,NetworkAuthority.Device prior,NetworkAuthority.Device refreshed,RelayDirectory.Sample sample){
        var next=plan.state();boolean changed=!Objects.equals(old,next);
        if(!changed)return writeDevice(s,prior,refreshed,sample,false).thenReturn(new Issued(plan.snapshot(),false,false));
        String id=room.id().toString(),net=room.networkId().toString(),node=next.relayNode();
        // The real writes are on the room and selected node generation row.
        // A competing allocation/renewal or room change must conflict.
        // A migration away from a node only reduces that node's reservation.
        return Mono.from(store.col("rooms").updateOne(s,and(eq("_id",id),eq("data.view.networkId",net),
                eq("data.view.membershipRevision",room.membershipRevision()),eq("data.view.revision",room.revision())),Updates.inc("networkFence",1L)))
            .flatMap(r->r.getMatchedCount()==1?Mono.empty():Mono.error(new SplitAuthority.Conflict()))
            .then(Mono.from(store.col("relay_generations").updateOne(s,and(eq("_id",node),eq("data",relays.generations().get(node))),Updates.inc("reservationFence",1L))))
            .flatMap(r->r.getMatchedCount()==1?Mono.empty():Mono.error(new SplitAuthority.Conflict()))
            .then(writeDevice(s,prior,refreshed,sample,true))
            .then(Mono.defer(()->old==null?Mono.from(store.col("network_allocations").insertOne(s,store.entityRow(net,next))).then():
                Mono.from(store.col("network_allocations").replaceOne(s,and(eq("_id",net),eq("data.revision",old.revision())),store.entityRow(net,next)))
                    .flatMap(r->r.getMatchedCount()==1?Mono.empty():Mono.error(new SplitAuthority.Conflict()))))
            .then(Mono.from(store.col("network_revisions").replaceOne(s,eq("_id",net),store.entityRow(net,next.revision()),new ReplaceOptions().upsert(true))))
            .thenReturn(new Issued(plan.snapshot(),true,old==null));
    }

    /** Retire abandoned allocations in bounded batches; never release a subnet before quarantine commits. */
    Mono<Integer> reclaim(){
        if(!network.enabled())return Mono.just(0);
        return store.scoped(store.transaction(s->store.metadata(s).then(Mono.defer(()->{
            long now=Instant.now().getEpochSecond();
            List<Bson> pipeline=List.of(Aggregates.lookup("rooms","_id","data.view.networkId","room"),
                Aggregates.match(exists("room.0",false)),Aggregates.limit(RECLAIM_BATCH),Aggregates.project(new Document("room",0)));
            return Flux.from(store.col("network_allocations").aggregate(s,pipeline)).collectList().flatMap(rows->
                Flux.fromIterable(rows).concatMap(row->{
                    String net=row.getString("_id");var state=store.value(row,NetworkAuthority.RoomState.class);
                    String slot=Integer.toString(state.subnet());
                    return Mono.from(store.col("network_quarantine").updateOne(s,eq("_id",slot),Updates.max("data",now+network.quarantineSeconds()),new com.mongodb.client.model.UpdateOptions().upsert(true)))
                        .then(Mono.from(store.col("network_allocations").deleteOne(s,and(eq("_id",net),eq("data.revision",state.revision())))))
                        .flatMap(r->r.getDeletedCount()==1?Mono.empty():Mono.error(new SplitAuthority.Conflict()))
                        .then(Mono.from(store.col("network_revisions").deleteOne(s,eq("_id",net)))).thenReturn(1);
                }).then(Mono.from(store.col("network_quarantine").deleteMany(s,lte("data",now))))
                    .thenReturn(rows.size()));
        }))));
    }
}
