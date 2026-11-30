package com.battleex.platform;

import com.battleex.competition.Competition;
import com.battleex.room.RoomDirectory;
import com.mongodb.client.model.Aggregates;
import com.mongodb.client.model.Accumulators;
import com.mongodb.client.model.Sorts;
import com.mongodb.client.model.Updates;
import com.mongodb.reactivestreams.client.ClientSession;
import org.bson.Document;
import org.bson.conversions.Bson;
import reactor.core.publisher.Flux;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Scheduler;

import java.time.Instant;
import java.util.*;

import static com.mongodb.client.model.Filters.*;

/** Game/mode/region-local assignment, coordinated with general activity writes. */
final class SplitMatchWorker {
    private static final int BATCH=16, CASUAL_PAGE=2*BATCH, QUERY_CHUNK=256, PARTITION_CONCURRENCY=4;
    private static final List<String> ACTIVE=List.of("WAITING","RUNNING");
    private final SplitAuthority store;
    private final Platform platform;
    SplitMatchWorker(SplitAuthority store,Platform platform){this.store=store;this.platform=platform;}

    record Partition(String game,Competition.Mode mode,String region) {
        Partition {
            Competition.game(game);
            if(mode==null||mode==Competition.Mode.TOURNAMENT)throw new IllegalArgumentException("invalid queue mode");
            region=Competition.normalizeRegion(region);
        }
        static Partition parse(String key){
            String[] p=key.split(":",-1);
            if(p.length!=3)throw new IllegalArgumentException("invalid queue partition");
            return new Partition(p[0],Competition.Mode.valueOf(p[1]),p[2]);
        }
        Bson filter(){return and(eq("data.gameId",game),eq("data.mode",mode.name()),eq("data.region",region));}
    }
    record Eligible(List<Competition.Ticket> tickets,Map<UUID,Platform.Session> sessions){}
    record Assignment(RoomDirectory.StoredRoom room,Competition.Match match){}
    record Batch(List<Assignment> assignments,List<Platform.Session> actors) {
        Batch {assignments=List.copyOf(assignments);actors=List.copyOf(actors);}
        static Batch empty(){return new Batch(List.of(),List.of());}
    }

    /** No full domain load merely to learn whether maintenance is necessary. */
    Mono<Boolean> maintenanceDue(){
        return store.scoped(store.transaction(s->store.metadata(s).then(Mono.defer(()->{
            Instant now=Instant.now();
            return Mono.from(store.col("sessions").find(s,lte("expiresEpoch",now.toEpochMilli())).projection(new Document("_id",1)).first())
                .hasElement().flatMap(expired->expired?Mono.just(true):
                    Mono.from(store.col("matches").find(s,and(eq("data.state","AWAITING_RESULT"),lte("data.resultDeadline",now.getEpochSecond())))
                        .projection(new Document("_id",1)).first()).hasElement());
        }))));
    }
    private Mono<List<Partition>> partitions(Set<String> configured){
        if(!configured.isEmpty())return Mono.fromSupplier(()->configured.stream().sorted().map(Partition::parse).toList());
        // Only discover queue keys with at least two tickets. No global room,
        // match history or leaderboard restore. A key appearing after this
        // snapshot will be discovered on the next scheduled tick.
        return store.scoped(store.transaction(s->store.metadata(s).thenMany(
            Flux.from(store.col("matchmaking_tickets").aggregate(s,List.of(
                Aggregates.group(new Document("game","$data.gameId").append("mode","$data.mode").append("region","$data.region"),
                    Accumulators.sum("count",1),Accumulators.min("oldest","$data.queuedAt")),
                Aggregates.match(gte("count",2)),Aggregates.sort(Sorts.ascending("oldest","_id.game","_id.mode","_id.region"))))))
            .map(d->{Document id=d.get("_id",Document.class);
                return new Partition(id.getString("game"),Competition.Mode.valueOf(id.getString("mode")),id.getString("region"));
            }).collectList()));
    }
    Mono<Void> tick(Set<String> configured,Scheduler worker){
        return partitions(configured).flatMapMany(Flux::fromIterable)
            .flatMapDelayError(p->assign(p,worker),PARTITION_CONCURRENCY,1).then();
    }
    private Mono<Batch> assign(Partition partition,Scheduler worker){
        return store.scoped(store.transaction(s->store.metadata(s).then(Mono.defer(()->{
            long now=Instant.now().getEpochSecond();
            Mono<Eligible> candidates=partition.mode()==Competition.Mode.CASUAL?
                casualPage(s,partition,now,null,new Eligible(List.of(),Map.of())):
                Flux.from(store.col("matchmaking_tickets").find(s,partition.filter()).sort(Sorts.ascending("data.queuedAt","_id")))
                    .map(d->store.value(d,Competition.Ticket.class)).collectList()
                    .flatMap(tickets->eligible(s,partition,tickets,now));
            return candidates.flatMap(eligible->{
                if(eligible.tickets().size()<2)return Mono.just(Batch.empty());
                return ratings(s,partition,eligible.tickets())
                    .flatMap(ratings->Mono.fromCallable(()->plan(partition,eligible,ratings,now)).subscribeOn(worker))
                    .flatMap(batch->commit(s,batch));
            });
        })))).doOnNext(batch->store.recordMatchAssignments(batch.assignments()));
    }

    // The domain orders equal-second tickets by Java UUID comparison, not
    // by the lexical BSON _id. Inspect the complete cutoff timestamp,
    // retaining only the best 2*BATCH eligible tickets in domain order.
    // Unavailable accounts cannot permanently hide later eligible players.
    private static final Comparator<Competition.Ticket> TICKET_ORDER=
        Comparator.comparingLong(Competition.Ticket::queuedAt).thenComparing(t->t.user().id());
    private record Cursor(long queuedAt,String id){}
    private Mono<Eligible> casualPage(ClientSession s,Partition partition,long now,Cursor after,Eligible selected){
        Bson filter=partition.filter();
        if(after!=null)filter=and(filter,or(gt("data.queuedAt",after.queuedAt()),
            and(eq("data.queuedAt",after.queuedAt()),gt("_id",after.id()))));
        if(selected.tickets().size()==2*BATCH)filter=and(filter,lte("data.queuedAt",selected.tickets().getLast().queuedAt()));
        return Flux.from(store.col("matchmaking_tickets").find(s,filter)
                .sort(Sorts.ascending("data.queuedAt","_id")).limit(CASUAL_PAGE))
            .map(d->store.value(d,Competition.Ticket.class)).collectList().flatMap(page->{
                if(page.isEmpty())return Mono.just(selected);
                return eligible(s,partition,page,now).flatMap(valid->{
                    List<Competition.Ticket> best=new ArrayList<>(selected.tickets());
                    best.addAll(valid.tickets());best.sort(TICKET_ORDER);
                    if(best.size()>2*BATCH)best=new ArrayList<>(best.subList(0,2*BATCH));
                    Map<UUID,Platform.Session> sessions=new HashMap<>();
                    for(var t:best){
                        UUID id=t.user().id();
                        sessions.put(id,Objects.requireNonNull(valid.sessions().getOrDefault(id,selected.sessions().get(id))));
                    }
                    var next=new Eligible(List.copyOf(best),Map.copyOf(sessions));
                    var last=page.getLast();
                    if(page.size()<CASUAL_PAGE||best.size()==2*BATCH&&last.queuedAt()>best.getLast().queuedAt())
                        return Mono.just(next);
                    return Mono.defer(()->casualPage(s,partition,now,new Cursor(last.queuedAt(),last.user().id().toString()),next));
                });
            });
    }
    private Mono<Eligible> eligible(ClientSession s,Partition p,List<Competition.Ticket> tickets,long now){
        // Scope all joins to this partition's candidate IDs. Chunk the $in
        // queries so a large queue does not create an oversized BSON query.
        return Flux.fromIterable(tickets).buffer(QUERY_CHUNK).concatMap(chunk->{
            List<String> ids=chunk.stream().map(t->t.user().id().toString()).toList();
            return Flux.from(store.col("sessions").find(s,and(in("_id",ids),gt("expiresEpoch",Instant.ofEpochSecond(now).toEpochMilli()))))
                .map(d->store.value(d,Platform.Session.class))
                .filter(session->session.expiresAt().isAfter(Instant.now()))
                .collectMap(session->session.user().id()).flatMap(sessions->{
                    if(sessions.isEmpty())return Mono.just(new Eligible(List.of(),Map.of()));
                    Set<UUID> excluded=new HashSet<>();
                    return Flux.from(store.col("suspensions").find(s,and(in("data.target.id",ids),eq("data.revokedAt",null),
                            or(eq("data.until",null),gt("data.until",now)))))
                        .doOnNext(d->excluded.add(UUID.fromString(d.get("data",Document.class).get("target",Document.class).getString("id")))).then()
                        .thenMany(Flux.from(store.col("rooms").find(s,in("data.view.members.userId",ids))))
                        .doOnNext(d->store.value(d,RoomDirectory.StoredRoom.class).view().members().forEach(m->excluded.add(m.userId()))).then()
                        .thenMany(Flux.from(store.col("tournament_matches").find(s,in("data.checkedIn",ids))))
                        .doOnNext(d->d.get("data",Document.class).getList("checkedIn",String.class).forEach(id->excluded.add(UUID.fromString(id)))).then()
                        .thenMany(Flux.from(store.col("matches").find(s,and(in("data.players.id",ids),in("data.state",
                            p.mode()==Competition.Mode.RANKED?List.of("WAITING","RUNNING","AWAITING_RESULT"):ACTIVE)))))
                        .doOnNext(d->store.value(d,Competition.Match.class).players().forEach(u->excluded.add(u.id()))).then()
                        .then(Mono.fromSupplier(()->{
                            List<Competition.Ticket> valid=chunk.stream().filter(t->{
                                Platform.Session session=sessions.get(t.user().id());
                                return session!=null&&session.user().equals(t.user())&&!excluded.contains(t.user().id());
                            }).toList();
                            return new Eligible(valid,Map.copyOf(sessions));
                        }));
                });
        }).collectList().map(chunks->{
            List<Competition.Ticket> valid=new ArrayList<>();Map<UUID,Platform.Session> sessions=new HashMap<>();
            chunks.forEach(c->{valid.addAll(c.tickets());sessions.putAll(c.sessions());});
            return new Eligible(valid,sessions);
        });
    }
    private Mono<List<Competition.Rating>> ratings(ClientSession s,Partition p,List<Competition.Ticket> tickets){
        if(p.mode()!=Competition.Mode.RANKED)return Mono.just(List.of());
        return Flux.fromIterable(tickets).map(t->p.game()+":"+t.user().id()).buffer(QUERY_CHUNK)
            .concatMap(ids->Flux.from(store.col("ratings").find(s,in("_id",ids))).map(d->store.value(d,Competition.Rating.class))).collectList();
    }
    private Batch plan(Partition p,Eligible eligible,List<Competition.Rating> ratings,long now){
        Competition local=platform.scopedCompetition();
        if(p.mode()==Competition.Mode.RANKED&&!local.authority().enabled(p.game()))throw new IllegalStateException("ranked result authority not configured");
        local.importState(new Competition.Dump(eligible.tickets(),List.of(),ratings));
        List<Assignment> assignments=new ArrayList<>();List<Platform.Session> actors=new ArrayList<>();
        for(int n=0;n<BATCH;n++){
            Competition.Pair pair=local.nextPair(now);
            if(pair==null)break;
            var a=pair.first();var b=pair.second();
            RoomDirectory rooms=new RoomDirectory();
            var room=rooms.create(a.user().id(),p.mode()==Competition.Mode.RANKED?"Ranked 1v1":"Casual 1v1",p.game(),2,RoomDirectory.Visibility.PRIVATE);
            rooms.join(b.user().id(),room.id(),rooms.invitation(a.user().id(),room.id()));
            var match=local.assign(pair,room.id(),now);
            assignments.add(new Assignment(rooms.exportState().getFirst(),match));
            actors.add(Objects.requireNonNull(eligible.sessions().get(a.user().id())));
            actors.add(Objects.requireNonNull(eligible.sessions().get(b.user().id())));
        }
        actors.sort(Comparator.comparing(a->a.user().id().toString()));
        return new Batch(assignments,actors);
    }
    private Mono<Batch> commit(ClientSession s,Batch batch){
        if(batch.assignments().isEmpty())return Mono.just(batch);
        List<String> ids=batch.actors().stream().map(a->a.user().id().toString()).toList();
        List<Bson> exactSessions=batch.actors().stream().map(a->and(eq("_id",a.user().id().toString()),eq("data.digest",a.digest()))).toList();
        List<Document> rooms=batch.assignments().stream().map(a->store.roomRow(a.room())).toList();
        List<Document> matches=batch.assignments().stream().map(a->store.entityRow(a.match().id().toString(),a.match())).toList();
        // Ticket deletion, both session fences, room and match ledger rows
        // either commit together or all roll back. Any concurrent general
        // state mutation touching these accounts uses the same fences.
        return Mono.from(store.col("sessions").updateMany(s,and(or(exactSessions),gt("expiresEpoch",Instant.now().toEpochMilli())),
                Updates.inc("activityFence",1L)))
            .flatMap(r->r.getMatchedCount()==ids.size()?Mono.empty():Mono.error(new SplitAuthority.Conflict()))
            .then(Mono.from(store.col("matchmaking_tickets").deleteMany(s,in("_id",ids))))
            .flatMap(r->r.getDeletedCount()==ids.size()?Mono.empty():Mono.error(new SplitAuthority.Conflict()))
            .then(Mono.from(store.col("rooms").insertMany(s,rooms)))
            .then(Mono.from(store.col("matches").insertMany(s,matches))).thenReturn(batch);
    }
}
