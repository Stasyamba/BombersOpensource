# First-catalogue hero source preflight

All sources are from `reference/Bombers-Client-New` commit `e4ac8519f332fec311d887f693e719fd3d595c03`; no older reference was used. Extractor: JPEXS FFDec `26.2.1`, Java `25.0.1`; source ZIP SHA-256 `0333b56998a55bd83f4e0deb678a811fcdc45607582b4f5dd438309c8c3ad5ce`.

| hero | SWC source / SHA-256 | library.swf SHA-256 | class ID (within this SWF) | base image tags (up,left,right,down) | overlay image tags (up,left,right,down) | default tint on base only |
| --- | --- | --- | --- | --- | --- | --- |
| FuryJoe | `src/engine/content/common/bombers/FuryJoe.swc` / `93257e10b43bf0d4bd104cba09e27bac3368621fe2aa44d606df96faa7c65441` | `9f728f16be1a7242a5118a7ff51e4ddafc49d65cf3ed80909eee0d1f4d5d9624` | 53 | 30,33,36,39 | none,43,46,49 | RGB x0.6 + (0,0,102) |
| R2D2 | `src/engine/content/common/bombers/R2D2.swc` / `2c69c78de3cba093487c26f14d24528c93180a1269f3dfe4adab6f64ce5e7dc9` | `dbee66f8c7673b9f99d054fb44aba9abaac1ac5fdb14ca2b1fc8c873b0292f04` | 76 | 56,59,62,65 | none,69,71,73 | RGB x0.8 + (0,0,51) |
| Zombie | `src/engine/content/common/bombers/Zombie.swc` / `6d9e5ce02fd84bd9e22dfbed74610ca628797d2e987b47f5f1a0aa64a63f8362` | `fd9bfc3d0a3b5c374f53bbc673ec744a8844bb1d2c35c69faa52dc3aca6517f7` | 76 | 54,57,60,63 | 67,69,71,73 | RGB x0.6 + (0,0,102) |

All image tags export as 40x40 PNG through `java -jar ffdec.jar -export image,symbolClass OUT library.swf`. For each row alpha-compose base then overlay; AS3 maps direction `up,left,right,down` to child frames `1,2,3,4` (`none` shares down). The constructor selects mode 0, down and tint 1; placement transforms are absent.

Evidence files: `fury-script/scripts/FuryJoe.as`, `r2-script/scripts/R2D2.as`, `zombie-script/scripts/Zombie.as`; class CSVs in each `*-export/symbolClass/symbols.csv`; temporary exports are in the matching `*-export/images/` directories. `catalog.xml` in each unpacked SWC records the component archive.

The SWC catalogues identify classes and build metadata but no per-artwork author; preserve the repository/commit/path provenance above and do not infer a visual author.

Every root SWF has one 40x40 frame at 24 fps. Its two nested child timelines provide the four static directions; there is no walk-cycle frame sequence. This establishes source reconstruction only and does not accept G-UI or G-CONTENT.
