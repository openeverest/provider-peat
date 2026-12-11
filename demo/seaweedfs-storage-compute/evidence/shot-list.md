# Suggested visual capture

1. **Overview:** OpenEverest `Instances` view with `seaweedfs` and `demo` ready.
2. **Durable storage:** SeaweedFS volume/filer PVCs and the S3 snapshot command.
3. **Compute running:** PEAT Database status shows `Ready`, `awake=true`; terminal
   shows the original compute Pod name and UID.
4. **Compute gone:** Database stays `Ready` with `awake=false`; the compute
   namespace has zero Pods while all SeaweedFS Pods remain running.
5. **Wake and verify:** terminal shows the wake time, the different compute
   Pod UID, and the original dataset fingerprint.
6. **Create a branch:** OpenEverest shows the `demo-dev` Instance created from
   `parent: demo` with copy method `peat-timeline`.
7. **Independent writes:** side-by-side parent and child queries show the same
   inherited history with different post-branch rows.
8. **Architecture:** render `architecture.mmd` beside the walkthrough.
