package com.battleex.platform;

import org.bson.Document;
import org.junit.jupiter.api.Test;
import java.util.*;
import static org.junit.jupiter.api.Assertions.*;

class SplitActivityWritesTest {
    private static SplitSchema.Key key(String collection,String id){return new SplitSchema.Key(collection,id);}
    private static Document room(String... users){
        return new Document("data",new Document("view",new Document("members",
                Arrays.stream(users).map(u->new Document("userId",u)).toList())));
    }
    private static Document match(String... users){
        return new Document("data",new Document("players",Arrays.stream(users).map(u->new Document("id",u)).toList()));
    }
    private static Document slot(String... users){return new Document("data",new Document("checkedIn",List.of(users)));}
    @Test void includesOldAndNewActivityOwnersButNotSessionsAlreadyWritten(){
        var room=key("rooms","r");var ticket=key("matchmaking_tickets","queued");
        var slot=key("tournament_matches","event:1");var match=key("matches","m");
        var session=key("sessions","deleted");
        Map<SplitSchema.Key,Document> before=Map.of(room,room("removed","remaining"),slot,slot("checkedOut"),
                match,match("oldPlayer","deleted"),ticket,new Document(),session,new Document());
        Map<SplitSchema.Key,Document> next=Map.of(room,room("remaining","joined"),slot,slot("checkedIn"),
                match,match("oldPlayer","newPlayer"));
        assertEquals(Set.of("removed","remaining","joined","checkedOut","checkedIn","oldPlayer","newPlayer","queued"),
                SplitActivityWrites.affectedAccounts(before,next,Set.of(ticket,session)));
    }
    @Test void unrelatedHistoryAndNetworkWritesDoNotLockAllSessions(){
        assertEquals(Set.of(),SplitActivityWrites.affectedAccounts(Map.of(),
                Map.of(key("reports","r"),new Document(),key("network_allocations","n"),new Document()),Set.of()));
    }
}
