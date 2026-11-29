-------------------------- MODULE OrderedPlan --------------------------
EXTENDS Integers, Sequences
CONSTANT Fault
VARIABLES phase, input, cached, skipped, built, clean, finished
vars == <<phase,input,cached,skipped,built,clean,finished>>
Differences == {"same","provider","version","digest","platform","policy","second"}
\* A collision-free tuple stands for canonical serialization followed by SHA.
First(x) == IF x \in {"same","second"} THEN "base" ELSE x
Key(x,n) == IF n = 1 THEN <<First(x)>> ELSE <<First(x), IF x="second" THEN "other" ELSE "pip">>
Available(n) == n \in cached
Longest == IF Available(2) /\ Key(input,2)=Key("same",2) THEN 2
           ELSE IF Available(1) /\ Key(input,1)=Key("same",1) THEN 1 ELSE 0
Init == /\ phase="parse" /\ input \in Differences /\ cached \in SUBSET {1,2}
        /\ skipped=0 /\ built=0 /\ clean=TRUE /\ finished=FALSE
Parse == /\ phase="parse"
         /\ phase' \in {"explicit","legacy",IF Fault="downgrade" THEN "ignored" ELSE "old rejected"}
         /\ UNCHANGED <<input,cached,skipped,built,clean,finished>>
Legacy == /\ phase="legacy" /\ phase'=IF Fault="legacy" THEN "changed legacy bytes" ELSE "legacy bytes"
          /\ UNCHANGED <<input,cached,skipped,built,clean,finished>>
Restore == /\ phase="explicit" /\ skipped'=IF Fault="key" /\ Available(2) THEN 2 ELSE Longest
           /\ built'=skipped' /\ phase'="staging" /\ UNCHANGED <<input,cached,clean,finished>>
Install == /\ phase="staging" /\ built<2 /\ built'=built+1
           /\ clean' \in (IF built=1 THEN BOOLEAN ELSE {TRUE})
           /\ phase'=IF clean' \/ Fault="ownership" THEN "staging" ELSE "failed"
           /\ UNCHANGED <<input,cached,skipped,finished>>
Finish == /\ phase="staging" /\ built=2 /\ phase'="validated" /\ finished'=TRUE
          /\ UNCHANGED <<input,cached,skipped,built,clean>>
Fail == /\ phase \in {"staging","explicit"} /\ phase'="failed"
        /\ UNCHANGED <<input,cached,skipped,built,clean,finished>>
Record == /\ (phase="validated" \/ (phase="failed" /\ Fault="record"))
          /\ phase'="ready" /\ UNCHANGED <<input,cached,skipped,built,clean,finished>>
Stop == /\ phase \in {"old rejected","ignored","legacy bytes","changed legacy bytes","failed","ready"}
        /\ UNCHANGED vars
Next == Parse \/ Legacy \/ Restore \/ Install \/ Finish \/ Fail \/ Record \/ Stop
DowngradeRejected == phase # "ignored"
LegacyUnchanged == phase # "changed legacy bytes"
ExpectedPrefix == IF 2 \in cached /\ input="same" THEN 2
                  ELSE IF 1 \in cached /\ input \in {"same","second"} THEN 1 ELSE 0
CompatiblePrefix == phase \in {"staging","validated","ready"} => skipped=ExpectedPrefix
Ownership == phase \in {"staging","validated","ready"} => clean
CompleteBeforeReady == phase="ready" => finished /\ built=2
Spec == Init /\ [][Next]_vars
=======================================================================
