------------------------- MODULE LeaseSafety -------------------------
VARIABLES device, lease, provider, offer_owner, owner

vars == <<device, lease, provider, offer_owner, owner>>

Init == /\ device = "eligible" /\ lease = "pending" /\ provider = "ready" /\ offer_owner = "none" /\ owner = "none"

OfferToA ==
  /\ device = "eligible" /\ lease = "pending" /\ provider = "ready"
  /\ lease' = "offered" /\ offer_owner' = "a" /\ owner' = "none" /\ UNCHANGED <<device, provider>>

OfferToB ==
  /\ device = "eligible" /\ lease = "pending" /\ provider = "ready"
  /\ lease' = "offered" /\ offer_owner' = "b" /\ owner' = "none" /\ UNCHANGED <<device, provider>>

AcceptByA ==
  /\ device = "eligible" /\ lease = "offered" /\ offer_owner = "a"
  /\ lease' = "active" /\ owner' = "a" /\ UNCHANGED <<device, provider, offer_owner>>

AcceptByB ==
  /\ device = "eligible" /\ lease = "offered" /\ offer_owner = "b"
  /\ lease' = "active" /\ owner' = "b" /\ UNCHANGED <<device, provider, offer_owner>>

InvalidAcceptByA ==
  /\ device = "eligible" /\ lease = "offered" /\ offer_owner = "b"
  /\ UNCHANGED vars

InvalidAcceptByB ==
  /\ device = "eligible" /\ lease = "offered" /\ offer_owner = "a"
  /\ UNCHANGED vars

OfferExpires ==
  /\ lease = "offered"
  /\ lease' = "pending" /\ offer_owner' = "none" /\ owner' = "none" /\ UNCHANGED <<device, provider>>

Complete ==
  /\ lease = "active"
  /\ lease' = "terminal" /\ UNCHANGED <<device, provider, offer_owner, owner>>

Expire ==
  /\ lease = "active"
  /\ lease' = "pending" /\ offer_owner' = "none" /\ owner' = "none" /\ UNCHANGED <<device, provider>>

BlockDevice ==
  /\ device = "eligible"
  /\ device' = "blocked"
  /\ lease' = IF lease \in {"offered", "active"} THEN "cancelled" ELSE lease
  /\ offer_owner' = IF lease \in {"offered", "active"} THEN "none" ELSE offer_owner
  /\ owner' = IF lease \in {"offered", "active"} THEN "none" ELSE owner
  /\ UNCHANGED <<provider>>

RestoreDevice ==
  /\ device = "blocked"
  /\ device' = "eligible"
  /\ lease' = IF lease = "cancelled" THEN "pending" ELSE lease
  /\ UNCHANGED <<provider, offer_owner, owner>>

StopProvider ==
  /\ provider = "ready"
  /\ provider' = "stopped"
  /\ lease' = IF lease \in {"offered", "active"} THEN "cancelled" ELSE lease
  /\ offer_owner' = IF lease \in {"offered", "active"} THEN "none" ELSE offer_owner
  /\ owner' = IF lease \in {"offered", "active"} THEN "none" ELSE owner
  /\ UNCHANGED <<device>>

ResumeProvider ==
  /\ provider = "stopped"
  /\ provider' = "ready"
  /\ lease' = IF lease = "cancelled" THEN "pending" ELSE lease
  /\ UNCHANGED <<device, offer_owner, owner>>

Done == UNCHANGED vars

Next == OfferToA \/ OfferToB \/ AcceptByA \/ AcceptByB \/ InvalidAcceptByA \/ InvalidAcceptByB \/ OfferExpires \/ Complete \/ Expire \/ BlockDevice \/ RestoreDevice \/ StopProvider \/ ResumeProvider \/ Done
Spec == Init /\ [][Next]_vars

TypeInvariant == /\ device \in {"eligible", "blocked"} /\ lease \in {"pending", "offered", "active", "cancelled", "terminal"} /\ provider \in {"ready", "stopped"} /\ offer_owner \in {"none", "a", "b"} /\ owner \in {"none", "a", "b"}
BlockedDeviceHasNoLease == device = "blocked" => lease # "active"
StoppedProviderHasNoLease == provider = "stopped" => lease # "active"
OnlyOfferOwnerActivatesLease == lease = "active" => owner = offer_owner
TerminalLeaseDoesNotReactivate == [] (lease = "terminal" => [] (lease = "terminal"))
======================================== MODULE LeaseSafety ========================================
