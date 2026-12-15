## Findings

**Saving a role destroys routing**

1. **Changing one role's preset deletes every other profile and role.**
   *(read)* `ModelsModel.persist` sends `RoutingUpdate(profiles: {<default>:
   {<role>: <binding>}})` (`models_model.dart`, the `role` case). The agent's
   `SetRouting` replaces `cfg.AgentProfiles` with the map it receives
   (`internal/acp/config.go`, `SetRouting`, `cfg.AgentProfiles = profiles`). Its
   comment, "Omitted fields keep their values", holds for the three top-level
   fields only.
2. **A role cannot be put back on the active preset.** *(read)* The section
   offers "No preset: this role runs the active preset", which sends
   `Binding(preset: '')`. The agent refuses it: "set exactly one of preset or
   customAgent".
3. **Under the implicit default profile, the first edit changes other roles.**
   *(read)* With `single` synthesized (factory-ready finding 5), the write
   stores a `single` profile binding one role. The other roles then follow that
   binding (`AgentProfile.EffectiveBinding`) instead of the active preset they
   ran before.

**Shown, but not editable**

4. **Presets are read only.** *(read)* The `preset` case of `persist` does
   nothing, and `setPresets` has no caller. Adding a model means editing the
   config file.
5. **Webhooks cannot be added, changed or removed.** *(read)* `NotificationsModel.persist`
   returns its argument unchanged, and `saveNotifications` has no caller.
6. **A webhook with no events receives nothing**, *(read)* but the row says
   `Every event`. The notifier skips a webhook whose `Events` does not contain
   the event (`web/bridge/notify.go`, `containsString(h.Events, msg.Event)`).
7. **A secret cannot be deleted.** *(read)* `deleteSecret` has no caller.
8. **An environment cannot be deleted.** *(read)* `deleteEnvironment` has no
   caller. The bridge refuses to delete one that is in use
   (`templateInUse`).

**Wrong words**

9. **Access describes a token that no longer exists.** *(read)* Its first row
   says the Studio "holds a bearer token for its host". One-daemon removed
   bearer tokens, and nothing passes `tokenHeld`, so the row always says `No
   token`. A daemon's web listener is authenticated by the operator's proxy
   (one-daemon D10).