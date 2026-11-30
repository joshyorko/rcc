---- MODULE PackageContent ----
CONSTANT CheckOrigin
VARIABLES phase, cache, catalog, library, part
vars == <<phase, cache, catalog, library, part>>
Init == /\ phase = "cache" /\ cache \in {"expected", "other"}
        /\ catalog = "none" /\ library = "none" /\ part = "none"
Stage == /\ phase = "cache"
         /\ phase' = IF CheckOrigin /\ cache # "expected" THEN "rejected" ELSE "staged"
         /\ UNCHANGED <<cache, catalog, library, part>>
Record == /\ phase = "staged" /\ phase' = "stored"
          /\ catalog' = cache /\ library' = cache /\ UNCHANGED <<cache, part>>
StorageFault == /\ phase = "stored" /\ library = catalog
                /\ library' = IF catalog = "expected" THEN "other" ELSE "expected"
                /\ UNCHANGED <<phase, cache, catalog, part>>
Copy == /\ phase = "stored" /\ part' = library /\ phase' = "copied"
        /\ UNCHANGED <<cache, catalog, library>>
Verify == /\ phase = "copied"
          /\ phase' = IF part = catalog THEN "verified" ELSE "rejected"
          /\ UNCHANGED <<cache, catalog, library, part>>
Publish == /\ phase = "verified" /\ phase' = "visible"
           /\ UNCHANGED <<cache, catalog, library, part>>
Done == /\ phase \in {"visible","rejected"} /\ UNCHANGED vars
Next == Stage \/ Record \/ StorageFault \/ Copy \/ Verify \/ Publish \/ Done
Spec == Init /\ [][Next]_vars
CatalogIntegrity == phase = "visible" => part = catalog
PackageIntegrity == phase = "visible" => part = "expected"
====
