-------------------------- MODULE ProviderLifecycle --------------------------
EXTENDS Naturals, FiniteSets
CONSTANT Fault
Writers == {"A", "B"}
VARIABLES holders, temp, published, admitted, candidate, link, identity, seen, verified
vars == <<holders, temp, published, admitted, candidate, link, identity, seen, verified>>
Init == /\ holders = {} /\ temp = [w \in Writers |-> "empty"]
        /\ published = "old" /\ admitted = FALSE
        /\ candidate = [valid |-> TRUE, version |-> TRUE, digest |-> TRUE, protocol |-> TRUE]
        /\ link = FALSE /\ identity = 0 /\ seen = 0 /\ verified = FALSE
Acquire(w) == /\ w \notin holders /\ (holders = {} \/ Fault = "lock")
              /\ holders' = holders \cup {w} /\ UNCHANGED <<temp,published,admitted,candidate,link,identity,seen,verified>>
Stage(w) == /\ w \in holders /\ temp[w] = "empty"
            /\ temp' = [temp EXCEPT ![w] = "partial"]
            /\ UNCHANGED <<holders,published,admitted,candidate,link,identity,seen,verified>>
Verify(w) == /\ w \in holders /\ temp[w] = "partial"
             /\ temp' = [temp EXCEPT ![w] = "verified"]
             /\ UNCHANGED <<holders,published,admitted,candidate,link,identity,seen,verified>>
Rename(w) == /\ w \in holders /\ (temp[w] = "verified" \/ (Fault = "publish" /\ temp[w] = "partial"))
             /\ published' = temp[w] /\ temp' = [temp EXCEPT ![w] = "empty"]
             /\ UNCHANGED <<holders,admitted,candidate,link,identity,seen,verified>>
Crash(w) == /\ w \in holders /\ holders' = holders \ {w}
            /\ temp' = [temp EXCEPT ![w] = IF @ = "empty" THEN "empty" ELSE "stale"]
            /\ UNCHANGED <<published,admitted,candidate,link,identity,seen,verified>>
Retry(w) == /\ w \in holders /\ temp[w] = "stale"
            /\ temp' = [temp EXCEPT ![w] = "empty"]
            /\ UNCHANGED <<holders,published,admitted,candidate,link,identity,seen,verified>>
Release(w) == /\ w \in holders /\ temp[w] = "empty" /\ holders' = holders \ {w}
              /\ UNCHANGED <<temp,published,admitted,candidate,link,identity,seen,verified>>
Invalidate(field) == /\ ~admitted /\ candidate[field] /\ candidate' = [candidate EXCEPT ![field] = FALSE]
                     /\ UNCHANGED <<holders,temp,published,admitted,link,identity,seen,verified>>
MakeLink == /\ ~admitted /\ ~link /\ link' = TRUE
            /\ UNCHANGED <<holders,temp,published,admitted,candidate,identity,seen,verified>>
ReplaceSameContent == /\ ~admitted /\ identity = 0 /\ identity' = 1
                      /\ UNCHANGED <<holders,temp,published,admitted,candidate,link,seen,verified>>
Check == /\ ~admitted /\ ~verified /\ candidate.valid /\ candidate.version /\ candidate.digest /\ candidate.protocol /\ ~link
         /\ verified' = TRUE /\ seen' = identity
         /\ UNCHANGED <<holders,temp,published,admitted,candidate,link,identity>>
Admit == /\ ~admitted /\ (verified \/ Fault = "admission") /\ (Fault = "admission" \/ (candidate.valid /\ candidate.version /\ candidate.digest /\ candidate.protocol /\ ~link))
         /\ (Fault = "identity" \/ identity = seen)
         /\ admitted' = TRUE /\ UNCHANGED <<holders,temp,published,candidate,link,identity,seen,verified>>
Next == (\E w \in Writers: Acquire(w) \/ Stage(w) \/ Verify(w) \/ Rename(w) \/ Crash(w) \/ Retry(w) \/ Release(w))
        \/ (\E f \in {"valid", "version", "digest", "protocol"}: Invalidate(f)) \/ MakeLink \/ ReplaceSameContent \/ Check \/ Admit
SingleWriter == Cardinality(holders) <= 1
VerifiedPublication == published \in {"old", "verified"}
SafeAdmission == admitted => (verified /\ candidate.valid /\ candidate.version /\ candidate.digest /\ candidate.protocol /\ ~link)
SameIdentity == admitted => identity = seen
Spec == Init /\ [][Next]_vars
=============================================================================
