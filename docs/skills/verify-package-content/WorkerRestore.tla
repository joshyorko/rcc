---- MODULE WorkerRestore ----
EXTENDS TLC
CONSTANT Policy
Workers == {"A", "B"}
Names == Workers \cup {"storage", "foreign"}
VARIABLES phase, owner, target, cloneAvailable, method, observer, op, inodes, objects, entries
vars == <<phase, owner, target, cloneAvailable, method, observer, op, inodes, objects, entries>>

Init == /\ phase = "requested" /\ owner \in Workers /\ cloneAvailable \in BOOLEAN
        /\ target = "unset" /\ method = "unset" /\ observer = "unset"
        /\ op = "unset" /\ inodes = [n \in Names |-> n]
        /\ objects = [n \in Names |-> "clean"] /\ entries = [n \in Names |-> "clean"]
Prepare == /\ phase = "requested" /\ phase' = "prepared"
           /\ method' = IF cloneAvailable THEN "clone" ELSE
                          IF Policy = "shared" THEN "shared inode" ELSE "copy"
           /\ inodes' = [n \in Names |-> IF method' = "shared inode" THEN "storage" ELSE n]
           /\ UNCHANGED <<owner, target, cloneAvailable, observer, op, objects, entries>>
Relocate == /\ phase = "prepared" /\ phase' = "ready"
            /\ target' \in IF Policy = "wrong target" THEN Workers ELSE {owner}
            /\ UNCHANGED <<owner, cloneAvailable, method, observer, op, inodes, objects, entries>>
Observe == /\ phase = "ready" /\ phase' = "observed"
           /\ observer' \in Workers
           /\ op' \in {"write", "mode", "file lock", "unlink", "bytecode"}
           /\ IF op' \in {"write","mode","file lock"}
                 THEN /\ objects' = [objects EXCEPT ![inodes[observer']] = op']
                      /\ UNCHANGED entries
                 ELSE /\ entries' = [entries EXCEPT ![observer'] = op']
                      /\ UNCHANGED objects
           /\ UNCHANGED <<owner, target, cloneAvailable, method, inodes>>
Done == /\ phase = "observed" /\ UNCHANGED vars
Next == Prepare \/ Relocate \/ Observe \/ Done
Spec == Init /\ [][Next]_vars
Fallback == phase # "requested" /\ ~cloneAvailable => method = "copy"
IntendedTarget == phase \in {"ready", "observed"} => target = owner
Isolation == phase = "observed" => \A n \in Names \ {observer} :
                                      objects[inodes[n]] = "clean" /\ entries[n] = "clean"
====
