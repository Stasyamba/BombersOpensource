# Zombie SWC export probe

- Date: 2026-09-09 Europe/Moscow
- Reference: `Bombers-Client-New` commit `e4ac8519f332fec311d887f693e719fd3d595c03`
- Input: `src/engine/content/common/bombers/Zombie.swc` -> `library.swf`
- Input SHA-256 (`Zombie.swc`): `6d9e5ce02fd84bd9e22dfbed74610ca628797d2e987b47f5f1a0aa64a63f8362`; extracted `library.swf`: `fd9bfc3d0a3b5c374f53bbc673ec744a8844bb1d2c35c69faa52dc3aca6517f7`
- Tool source: `https://github.com/jindrapetrik/jpexs-decompiler/releases/download/version26.2.1/ffdec_26.2.1.zip`
- ZIP SHA-256: `0333b56998a55bd83f4e0deb678a811fcdc45607582b4f5dd438309c8c3ad5ce`
- Published checksum: no checksum asset found on the official release page during the probe.
- Runtime: OpenJDK 25.0.1; JPEXS Free Flash Decompiler v26.2.1.
- Command: `java -jar ffdec.jar -export image zombie-export Zombie/library.swf`
- Result: 24 PNG image tags, 40x40 except `1.png` and `5.png` (42x36); SHA-256 listing: `export.sha256`.
- SymbolClass labels: `76 Zombie`, `53 FuryJoe`, `29 R2D2`, `8 Spider`, `4 SpiderRed` (`zombie-export/symbols.csv`).
- `-selectid 76 -export sprite` and `-select 76:1-4 -export frame` completed but produced no files: the SWF root has no placed character timeline for that class.
- No reference or workspace file was modified. Exported images are components; no character atlas was assembled.
