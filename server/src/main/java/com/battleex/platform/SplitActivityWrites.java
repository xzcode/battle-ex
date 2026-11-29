package com.battleex.platform;

import com.battleex.competition.Competition;
import com.battleex.room.RoomDirectory;
import com.mongodb.client.model.Sorts;
import com.mongodb.client.model.Updates;
import com.mongodb.reactivestreams.client.ClientSession;
import org.bson.Document;
import reactor.core.publisher.Flux;
import reactor.core.publisher.Mono;

import java.time.Instant;
import java.util.*;

import static com.mongodb.client.model.Filters.*;

/**
 * Scoped manual room admission and worker-mode queue ingress. Every mutation
 * takes the affected session's activity fence. General domain transactions
 * also take that fence when changing admission-relevant entities.
 *
 * All validation, the session write and entity changes share one Mongo
 * transaction. A competing session replacement/deletion or activity write
 * must conflict, even if the two operations otherwise write different rows.
 */
final class SplitActivityWrites {
    private final SplitAuthority store;
    private final Platform platform;
    SplitActivityWrites(SplitAuthority store,Platform platform){this.store=store;this.platform=platform;}
    record Change<T>(Optional<T> result,boolean changed){
        static <T> Change<T> fallback(){return new Change<>(Optional.empty(),false);}
        static <T> Change<T> of(T result,boolean changed){return new Change<>(Optional.of(result),changed);}
    }

    private Mono<Boolean> checkedIn(ClientSession s,String actor){
        return Mono.from(store.col("tournament_matches").find(s,eq("data.checkedIn",actor)).projection(new Document("_id",1)).first()).hasElement();
    }
    private Mono<Optional<RoomDirectory.StoredRoom>> activeRoom(ClientSession s,String actor){
        return Mono.from(store.col("rooms").find(s,eq("data.view.members.userId",actor)).first())
            .map(d->Optional.of(store.value(d,RoomDirectory.StoredRoom.class))).defaultIfEmpty(Optional.empty());
    }
    private Mono<Optional<Competition.Ticket>> ticket(ClientSession s,String actor){
        return store.optionalValue(s,"matchmaking_tickets",actor,Competition.Ticket.class);
    }
    private Mono<List<Competition.Match>> matches(ClientSession s,String actor){
        return Flux.from(store.col("matches").find(s,and(eq("data.players.id",actor),
            in("data.state",List.of("WAITING","RUNNING","AWAITING_RESULT")))).sort(Sorts.ascending("_id")))
            .map(d->store.value(d,Competition.Match.class)).collectList();
    }
    private Mono<Boolean> managed(ClientSession s,UUID room){
        return Mono.from(store.col("matches").find(s,and(eq("data.roomId",room.toString()),
            in("data.state",List.of("WAITING","RUNNING")))).projection(new Document("_id",1)).first()).hasElement();
    }
    private Mono<Void> lockActor(ClientSession s,Platform.Session actor){
        // A real write, not a read or set-to-same-value. The value is not a
        // client sequence or authority version; replacement at login is OK.
        return Mono.from(store.col("sessions").updateOne(s,and(eq("_id",actor.user().id().toString()),eq("data.digest",actor.digest())),
                Updates.inc("activityFence",1L)))
            .flatMap(r->r.getMatchedCount()==1?Mono.empty():Mono.error(new SplitAuthority.Conflict()));
    }
    private <T> Mono<Change<T>> scoped(String token,java.util.function.BiFunction<ClientSession,Platform.Session,Mono<Change<T>>> action){
        return store.scoped(store.transaction(s->store.metadata(s).then(store.session(s,token)).flatMap(actor->action.apply(s,actor))));
    }
    Mono<Change<RoomDirectory.RoomView>> create(String token,String name,String game,int capacity,RoomDirectory.Visibility visibility){
        Platform.validateRoomCreation(name,game,capacity);
        return scoped(token,(s,actor)->{
            String id=actor.user().id().toString();
            return ticket(s,id).flatMap(waiting->{
                if(waiting.isPresent())throw new IllegalStateException("cancel matchmaking before creating a room");
                return activeRoom(s,id).flatMap(room->{
                    if(room.isPresent())throw new IllegalStateException("already in an active room");
                    return checkedIn(s,id).flatMap(check->{
                        if(check)return Mono.just(Change.fallback());
                        var local=new RoomDirectory();var result=local.create(actor.user().id(),name,game,capacity,visibility);
                        return lockActor(s,actor).then(Mono.from(store.col("rooms").insertOne(s,store.roomRow(local.exportState().getFirst()))))
                            .thenReturn(Change.of(result,true));
                    });
                });
            });
        });
    }
    Mono<Change<RoomDirectory.RoomView>> join(String token,UUID roomId,String invite){
        return scoped(token,(s,actor)->{
            String id=actor.user().id().toString();
            return ticket(s,id).flatMap(waiting->{
                if(waiting.isPresent())throw new IllegalStateException("cancel matchmaking before joining a room");
                return managed(s,roomId).flatMap(isManaged->{
                    if(isManaged)throw new SecurityException("matchmaking rooms are assigned by the server");
                    return store.optionalValue(s,"rooms",roomId.toString(),RoomDirectory.StoredRoom.class)
                        .flatMap(found->{
                            var stored=found.orElseThrow(()->new IllegalArgumentException("room not found"));
                            // Use the room domain for invite checks, readiness
                            // reset, capacity and membership revision.
                            var local=new RoomDirectory();local.importState(List.of(stored));
                            return activeRoom(s,id).flatMap(active->{
                                if(active.isPresent()&&!active.get().view().id().equals(roomId)){
                                    // Preserve private invitation validation order.
                                    local.join(actor.user().id(),roomId,invite);
                                    throw new IllegalStateException("already in an active room");
                                }
                                var result=local.join(actor.user().id(),roomId,invite);
                                return checkedIn(s,id).flatMap(check->{
                                    if(check)return Mono.just(Change.fallback());
                                    if(result.equals(stored.view()))return Mono.just(Change.of(result,false));
                                    return lockActor(s,actor).then(Mono.from(store.col("rooms").replaceOne(s,
                                        and(eq("_id",roomId.toString()),eq("data.view.revision",stored.view().revision())),store.roomRow(local.exportState().getFirst()))))
                                        .flatMap(r->r.getMatchedCount()==1?Mono.just(Change.of(result,true)):Mono.error(new SplitAuthority.Conflict()));
                                });
                            });
                        });
                });
            });
        });
    }

    Mono<Change<Competition.View>> queue(String token,String game,Competition.Mode mode,String region,boolean cancel){
        return scoped(token,(s,actor)->{
            String id=actor.user().id().toString();
            return ticket(s,id).flatMap(prior->matches(s,id).flatMap(matches->{
                long now=Instant.now().getEpochSecond();
                // Expiry and check-in invalidation may have cross-entity
                // consequences; retain the existing general transaction.
                if(matches.stream().anyMatch(m->m.state()==Competition.State.AWAITING_RESULT&&m.resultDeadline()<=now))
                    return Mono.just(Change.fallback());
                var local=platform.scopedCompetition();
                local.importState(new Competition.Dump(prior.stream().toList(),matches,List.of()));
                if(cancel){
                    if(!local.cancel(actor.user().id()))return Mono.just(Change.of(local.view(actor.user().id()),false));
                    return lockActor(s,actor).then(Mono.from(store.col("matchmaking_tickets").deleteOne(s,eq("_id",id))))
                        .flatMap(r->r.getDeletedCount()==1?Mono.just(Change.of(local.view(actor.user().id()),true)):Mono.error(new SplitAuthority.Conflict()));
                }
                return activeRoom(s,id).flatMap(room->{
                    if(room.isPresent())throw new IllegalStateException("leave your active room before matchmaking");
                    local.enqueue(actor.user(),game,mode,now,region);
                    return checkedIn(s,id).flatMap(check->{
                        if(check)return Mono.just(Change.fallback());
                        var result=local.view(actor.user().id());
                        if(prior.isPresent())return Mono.just(Change.of(result,false));
                        return lockActor(s,actor).then(Mono.from(store.col("matchmaking_tickets").insertOne(s,store.entityRow(id,result.ticket()))))
                            .thenReturn(Change.of(result,true));
                    });
                });
            }));
        });
    }

    /**
     * General domain commits guard all affected activity owners. Old and new
     * rows are considered: removals and check-in clearing must conflict too.
     * Session replacements/deletions already write the same fence document.
     */
    static Set<String> affectedAccounts(Map<SplitSchema.Key,Document> before,Map<SplitSchema.Key,Document> upserts,Set<SplitSchema.Key> deletes){
        var changes=new TreeSet<SplitSchema.Key>();changes.addAll(upserts.keySet());changes.addAll(deletes);
        Set<String> affected=new TreeSet<>();
        for(var key:changes){
            if(key.collection().equals("matchmaking_tickets"))affected.add(key.id());
            else if(key.collection().equals("rooms")||key.collection().equals("matches")||key.collection().equals("tournament_matches")){
                collect(key,before.get(key),affected);collect(key,upserts.get(key),affected);
            }
        }
        for(var key:changes)if(key.collection().equals("sessions"))affected.remove(key.id());
        return affected;
    }
    private static void collect(SplitSchema.Key key,Document row,Set<String> affected){
        if(row==null)return;
        Document data=row.get("data",Document.class);
        switch(key.collection()){
            case "rooms" -> data.get("view",Document.class).getList("members",Document.class).forEach(m->affected.add(m.getString("userId")));
            case "matches" -> data.getList("players",Document.class).forEach(p->affected.add(p.getString("id")));
            case "tournament_matches" -> affected.addAll(data.getList("checkedIn",String.class));
            default -> throw new IllegalArgumentException("invalid activity entity");
        }
    }
}
