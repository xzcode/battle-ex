package com.battleex.platform;

import com.battleex.community.Teams;
import com.battleex.community.Tournaments;
import com.battleex.competition.Competition;
import com.battleex.competition.MatchArchive;
import com.battleex.moderation.Moderation;
import com.battleex.operations.Operations;
import com.battleex.room.RoomDirectory;
import com.mongodb.client.model.Sorts;
import com.mongodb.reactivestreams.client.ClientSession;
import org.bson.Document;
import org.bson.conversions.Bson;
import reactor.core.publisher.Flux;
import reactor.core.publisher.Mono;

import java.time.Instant;
import java.util.*;
import java.util.function.BiFunction;

import static com.mongodb.client.model.Filters.*;

/**
 * Read-only views over explicit entity rows. Each entry point authenticates
 * and reads all related rows in one snapshot transaction. No domain restore,
 * write fence or mutable process-local role cache is involved.
 */
final class SplitReadModels {
    private final SplitAuthority store;
    private final Platform platform;
    SplitReadModels(SplitAuthority store,Platform platform){
        this.store=store;this.platform=platform;
    }
    private static final Bson ALL=new Document();
    private static final Bson NEWEST=Sorts.orderBy(Sorts.descending("data.createdAt"),Sorts.ascending("_id"));
    private record Rows<T>(int total,List<T> rows){}
    private <T> Mono<T> read(String token,BiFunction<ClientSession,Platform.Session,Mono<T>> fn){
        return store.projection(token,fn);
    }
    private <T> Flux<T> rows(ClientSession s,String collection,Bson filter,Bson sort,Class<T> type){
        return Flux.from(store.col(collection).find(s,filter).sort(sort)).map(d->store.value(d,type));
    }
    private Mono<Long> count(ClientSession s,String collection,Bson filter){
        return Mono.from(store.col(collection).countDocuments(s,filter));
    }
    private <T> Mono<Rows<T>> page(ClientSession s,String collection,Bson filter,Bson sort,int offset,int limit,Class<T> type){
        SplitAuthority.page(offset,limit);
        return count(s,collection,filter).flatMap(total->Flux.from(store.col(collection).find(s,filter).sort(sort).skip(offset).limit(limit))
            .map(d->store.value(d,type)).collectList().map(r->new Rows<>(Math.toIntExact(total),r)));
    }
    private <T> Mono<T> required(ClientSession s,String collection,String id,Class<T> type,String missing){
        return Mono.from(store.col(collection).find(s,eq("_id",id)).first()).map(d->store.value(d,type))
            .switchIfEmpty(Mono.error(new IllegalArgumentException(missing)));
    }
    Mono<MatchArchive.Detail> matchDetail(String token,UUID id){
        return read(token,(s,actor)->Mono.from(store.col("matches").find(s,and(eq("_id",id.toString()),eq("data.players.id",actor.user().id().toString()))).first())
            .switchIfEmpty(Mono.error(new SecurityException("match participant required")))
            .map(d->store.value(d,Competition.Match.class)).flatMap(m->
                rows(s,"replays",eq("data.matchId",id.toString()),Sorts.ascending("data.createdAt","_id"),MatchArchive.Replay.class).collectList()
                    .flatMap(replays->rows(s,"match_consents",eq("data.matchId",id.toString()),Sorts.ascending("_id"),MatchArchive.Consent.class)
                        .map(MatchArchive.Consent::userId).collectList().map(approved->{
                            Set<UUID> users=new HashSet<>(approved);
                            return new MatchArchive.Detail(m,replays,users.contains(actor.user().id()),
                                m.state()==Competition.State.RUNNING&&m.players().stream().allMatch(p->users.contains(p.id())));
                        }))));
    }
    Mono<List<MatchArchive.Live>> liveMatches(String token){
        // Consent rows exist only for active matches. Fetch matching running
        // matches in bounded ID batches; never expose any other room fields.
        return read(token,(s,actor)->rows(s,"match_consents",ALL,Sorts.ascending("_id"),MatchArchive.Consent.class)
            .collectMultimap(MatchArchive.Consent::matchId,MatchArchive.Consent::userId)
            .flatMap(approved->Flux.fromIterable(approved.entrySet().stream().filter(e->new HashSet<>(e.getValue()).size()>=2)
                    .map(e->e.getKey().toString()).toList()).buffer(256)
                .concatMap(ids->rows(s,"matches",and(in("_id",ids),eq("data.state","RUNNING")),Sorts.ascending("_id"),Competition.Match.class))
                .filter(m->m.players().stream().allMatch(u->approved.getOrDefault(m.id(),List.of()).contains(u.id())))
                .map(m->new MatchArchive.Live(m.id(),m.gameId(),m.mode(),m.players(),m.startedAt()))
                .sort(Comparator.comparingLong(MatchArchive.Live::startedAt).thenComparing(MatchArchive.Live::matchId)).collectList()));
    }
    Mono<Moderation.Page<Moderation.Report>> ownReports(String token,int offset,int limit){
        return read(token,(s,actor)->page(s,"reports",eq("data.reporter.id",actor.user().id().toString()),NEWEST,offset,limit,Moderation.Report.class)
            .map(r->new Moderation.Page<>(offset,r.total(),r.rows())));
    }
    Mono<List<Moderation.Warning>> warnings(String token){
        return read(token,(s,actor)->rows(s,"reports",and(eq("data.target.id",actor.user().id().toString()),eq("data.status","WARNED")),
                Sorts.orderBy(Sorts.descending("data.reviewedAt"),Sorts.ascending("_id")),Moderation.Report.class)
            .map(r->new Moderation.Warning(r.id(),r.matchId(),r.resolution(),r.reviewedAt())).collectList());
    }
    private Mono<Operations.Access> access(ClientSession s,Platform.Session user,String key){
        // The credential/roots are immutable configuration. Delegated roles
        // must come from THIS snapshot, never the mutable Platform instance.
        platform.checkOperatorCredential(key);
        return rows(s,"operator_roles",eq("data.user.id",user.user().id().toString()),Sorts.ascending("_id"),Operations.Grant.class)
            .map(Operations.Grant::role).collectList().map(roles->platform.projectedOperatorAccess(user.user().id(),roles));
    }
    private <T> Mono<T> operator(String token,String key,java.util.function.Consumer<Operations.Access> check,
                                 BiFunction<ClientSession,Operations.Access,Mono<T>> fn){
        return read(token,(s,u)->access(s,u,key).flatMap(a->{check.accept(a);return fn.apply(s,a);}));
    }
    Mono<Operations.Access> operatorAccess(String token,String key){
        return operator(token,key,a->{},(s,a)->Mono.just(a));
    }
    Mono<Moderation.Page<Moderation.Report>> reviewReports(String token,String key,Moderation.Status status,int offset,int limit){
        return operator(token,key,Operations::requireModeration,(s,a)->page(s,"reports",status==null?ALL:eq("data.status",status.name()),NEWEST,offset,limit,Moderation.Report.class)
            .map(r->new Moderation.Page<>(offset,r.total(),r.rows())));
    }
    Mono<Moderation.Page<Moderation.Suspension>> suspensions(String token,String key,int offset,int limit){
        return operator(token,key,Operations::requireModeration,(s,a)->page(s,"suspensions",ALL,NEWEST,offset,limit,Moderation.Suspension.class)
            .map(r->new Moderation.Page<>(offset,r.total(),r.rows())));
    }
    Mono<List<Operations.Grant>> operatorRoles(String token,String key){
        return operator(token,key,Operations::requireRoot,(s,a)->rows(s,"operator_roles",ALL,Sorts.ascending("_id"),Operations.Grant.class)
            .sort(Comparator.comparing((Operations.Grant g)->g.user().id()).thenComparing(Operations.Grant::role)).collectList());
    }
    Mono<Teams.Page<Operations.Event>> operatorAudit(String token,String key,int offset,int limit){
        return operator(token,key,Operations::requireRoot,(s,a)->page(s,"audit_logs",ALL,Sorts.descending("ordinal"),offset,limit,Operations.Event.class)
            .map(r->new Teams.Page<>(offset,r.total(),r.rows())));
    }
    Mono<Teams.Page<Operations.RoomRow>> operatorRooms(String token,String key,int offset,int limit){
        return operator(token,key,Operations::requireRoot,(s,a)->page(s,"rooms",ALL,Sorts.ascending("_id"),offset,limit,RoomDirectory.StoredRoom.class)
            .map(r->new Teams.Page<>(offset,r.total(),r.rows().stream().map(RoomDirectory.StoredRoom::view)
                .map(v->new Operations.RoomRow(v.id(),v.name(),v.gameId(),v.visibility().name(),v.state().name(),v.host(),v.members().size(),v.capacity())).toList())));
    }
    Mono<Teams.Page<Operations.SessionRow>> operatorSessions(String token,String key,int offset,int limit){
        return operator(token,key,Operations::requireRoot,(s,a)->page(s,"sessions",gt("expiresEpoch",Instant.now().toEpochMilli()),Sorts.ascending("data.user.username","_id"),offset,limit,Platform.Session.class)
            .flatMap(r->{
                List<String> ids=r.rows().stream().map(v->v.user().id().toString()).toList();
                return rows(s,"rooms",in("data.view.members.userId",ids),Sorts.ascending("_id"),RoomDirectory.StoredRoom.class)
                    .collectList().flatMap(rooms->Flux.from(store.col("matchmaking_tickets").find(s,in("_id",ids)).projection(new Document("_id",1)))
                        .map(d->d.getString("_id")).collectList().map(queued->{
                            Map<UUID,UUID> active=new HashMap<>();
                            for(var room:rooms)for(var member:room.view().members())active.put(member.userId(),room.view().id());
                            var waiting=new HashSet<>(queued);
                            return new Teams.Page<>(offset,r.total(),r.rows().stream().map(v->new Operations.SessionRow(v.user(),v.expiresAt().getEpochSecond(),
                                active.get(v.user().id()),waiting.contains(v.user().id().toString()))).toList());
                        }));
            }));
    }
    Mono<Operations.Overview> overview(String token,String key){
        return operator(token,key,Operations::requireOverview,(s,a)->{
            Instant instant=Instant.now();long now=instant.getEpochSecond();
            record Count(String collection,Bson filter){}
            var queries=List.of(new Count("sessions",gt("expiresEpoch",instant.toEpochMilli())),new Count("rooms",ALL),
                new Count("matches",eq("data.state","RUNNING")),new Count("matchmaking_tickets",ALL),new Count("teams",ALL),
                new Count("tournaments",ALL),new Count("reports",eq("data.status","OPEN")),
                new Count("suspensions",and(eq("data.revokedAt",null),or(eq("data.until",null),gt("data.until",now)))));
            // Mongo driver sessions do not support parallel transactions.
            return Flux.fromIterable(queries).concatMap(c->count(s,c.collection(),c.filter())).collectList()
                .map(c->new Operations.Overview(c.get(0),c.get(1),c.get(2),c.get(3),c.get(4),c.get(5),c.get(6),c.get(7),true,store.metrics()));
        });
    }
    private record TeamHeader(UUID id,String name,String tag,String description,long createdAt){}
    private Mono<Teams.Team> hydrateTeam(ClientSession s,TeamHeader t){
        return rows(s,"team_members",eq("parent",t.id().toString()),Sorts.ascending("ordinal"),Teams.Member.class)
            .collectList().map(m->new Teams.Team(t.id(),t.name(),t.tag(),t.description(),t.createdAt(),m));
    }
    private Mono<Teams.Team> team(ClientSession s,String id){
        return required(s,"teams",id,TeamHeader.class,"team not found").flatMap(t->hydrateTeam(s,t));
    }
    Mono<Optional<Teams.Team>> myTeam(String token){
        return read(token,(s,u)->Mono.from(store.col("team_members").find(s,eq("data.user.id",u.user().id().toString())).first())
            .flatMap(d->team(s,d.getString("parent"))).map(Optional::of).defaultIfEmpty(Optional.empty()));
    }
    Mono<Teams.Detail> teamDetail(String token,UUID id){
        return read(token,(s,u)->team(s,id.toString()).flatMap(t->{
            boolean manager=t.members().stream().anyMatch(m->m.user().id().equals(u.user().id())&&m.role()!=Teams.Role.MEMBER);
            Mono<List<Teams.Application>> applications=manager?rows(s,"team_applications",eq("data.teamId",id.toString()),Sorts.ascending("data.at","data.user.id"),Teams.Application.class)
                .sort(Comparator.comparingLong(Teams.Application::at).thenComparing(a->a.user().id())).collectList():Mono.just(List.of());
            return applications.flatMap(list->Mono.from(store.col("team_applications").find(s,eq("_id",id+":"+u.user().id())).first())
                .hasElement().map(mine->new Teams.Detail(t,list,mine)));
        }));
    }
    Mono<Teams.Page<Teams.Team>> teams(String token,String search,int offset,int limit){
        SplitAuthority.page(offset,limit);
        String q=search==null?"":search.strip().toLowerCase(Locale.ROOT);
        // Preserve the existing Java Unicode substring and case-insensitive
        // sorting semantics; hydrate only page members, not all rosters.
        return read(token,(s,u)->rows(s,"teams",ALL,Sorts.ascending("_id"),TeamHeader.class)
            .filter(t->t.name().toLowerCase(Locale.ROOT).contains(q)||t.tag().toLowerCase(Locale.ROOT).contains(q))
            .sort(Comparator.comparing(TeamHeader::name,String.CASE_INSENSITIVE_ORDER).thenComparing(TeamHeader::id)).collectList()
            .flatMap(headers->Flux.fromIterable(headers).skip(offset).take(limit).concatMap(t->hydrateTeam(s,t)).collectList()
                .map(entries->new Teams.Page<>(offset,headers.size(),entries))));
    }
    private record EventHeader(UUID id,String name,String gameId,String description,int capacity,Platform.User organizer,long createdAt,
        Tournaments.State state,UUID champion,String cancellationReason){}
    private Mono<Tournaments.Event> hydrateEvent(ClientSession s,EventHeader e){
        String id=e.id().toString();
        return rows(s,"tournament_entries",eq("parent",id),Sorts.ascending("ordinal"),Tournaments.Entry.class).collectList()
            .flatMap(entries->rows(s,"tournament_matches",eq("parent",id),Sorts.ascending("ordinal"),Tournaments.Slot.class).collectList()
                .map(slots->new Tournaments.Event(e.id(),e.name(),e.gameId(),e.description(),e.capacity(),e.organizer(),e.createdAt(),e.state(),
                    entries,slots,e.champion(),e.cancellationReason())));
    }
    Mono<Tournaments.Event> event(String token,UUID id){
        return read(token,(s,u)->required(s,"tournaments",id.toString(),EventHeader.class,"tournament not found").flatMap(e->hydrateEvent(s,e)));
    }
    Mono<Teams.Page<Tournaments.Event>> events(String token,int offset,int limit){
        return read(token,(s,u)->page(s,"tournaments",ALL,NEWEST,offset,limit,EventHeader.class)
            .flatMap(r->Flux.fromIterable(r.rows()).concatMap(e->hydrateEvent(s,e)).collectList().map(v->new Teams.Page<>(offset,r.total(),v))));
    }
}
