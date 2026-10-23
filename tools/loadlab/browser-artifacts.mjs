import { writeFile } from 'node:fs/promises';

// Screenshot failure must not discard the already completed observation.
export async function saveBrowserObservation(output, report, screenshot) {
  await writeFile(output, JSON.stringify(report, null, 2) + '\n');
  if (!screenshot) return;
  try {
    await screenshot();
  } catch (error) {
    await writeFile(output, JSON.stringify({ ...report, artifact_error: error.message }, null, 2) + '\n');
    throw error;
  }
}
