export const title = "Lease safety";
export const state = (v) => `${v.device} device, ${v.lease} lease, ${v.provider} provider`;
export const group = (v) => v.provider === "stopped" ? "provider stopped" : v.device === "blocked" ? "device blocked" : v.lease === "active" ? "active work" : "safe";
export const colors = { "provider stopped": "pink", "device blocked": "orange", "active work": "teal", safe: "blue" };
export const step = (action) => ({
  OfferToA: "the scheduler offers work to device a",
  OfferToB: "the scheduler offers work to device b",
  AcceptByA: "device a accepts its own offered lease",
  AcceptByB: "device b accepts its own offered lease",
  InvalidAcceptByA: "device a attempts to accept device b's offer",
  InvalidAcceptByB: "device b attempts to accept device a's offer",
  OfferExpires: "the offer expires",
  Complete: "the runner completes work",
  Expire: "the lease expires",
  BlockDevice: "the device becomes ineligible",
  RestoreDevice: "the device becomes eligible",
  StopProvider: "a provider restriction stops work",
  ResumeProvider: "an admin resumes the provider",
  Done: null,
}[action]);
