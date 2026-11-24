type SelectedAudio = { effects: Set<string>; music: Set<string> }
export function validateAudioSet(set?: string): SelectedAudio
export function copyPublicAssets(publicDir: string, outDir: string, selected: SelectedAudio): void
