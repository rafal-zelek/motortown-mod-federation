# UE4SS signatures

A `.lua` file here is installed to `ue4ss/UE4SS_Signatures/`. UE4SS 4.0.0 then uses
it instead of its own pattern, and stops if it does not match. `mtpm` refuses to
install when one does not match exactly once in the server program.

There are none now:

- `GUObjectArray.lua`: the old pattern has no match in server build 0.7.21. The
  pattern built into UE4SS 4.0.0 finds the right address.
- `FText_Constructor.lua`: UE4SS 4.0.0 names this file in a log hint, but never
  reads it.

If a later server needs `GUObjectArray.lua`, this pattern from
[MTDediMod](https://github.com/ASEAN-Motor-Club/MTDediMod/pull/62) (MIT, Copyright
2025 drpsyko101) has one match in build 0.7.21:
`89 47 08 33 DB 48 8D 0D ?? ?? ?? ??`, with the `lea` at `+5`.
