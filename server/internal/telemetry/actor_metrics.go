package telemetry

import "sync/atomic"

// ActorMetrics is an actor-owned instrumentation cell. Writers use atomics and
// fixed arrays only; it never takes an exporter lock, sends a channel value, or
// performs I/O from the game loop.
type ActorMetrics struct {
	steps                   atomic.Uint64
	stepSkipped             atomic.Uint64
	stepCleanUS             atomic.Uint64
	stepTotalUS             atomic.Uint64
	stepLateUS              atomic.Uint64
	worldAdvancedUS         atomic.Uint64
	inputsRead              atomic.Uint64
	inputsApplied           atomic.Uint64
	snapshotCreated         atomic.Uint64
	snapshotEnqueued        atomic.Uint64
	snapshotDropped         atomic.Uint64
	writerDropped           atomic.Uint64
	writerCount             atomic.Uint64
	writerTotalUS           atomic.Uint64
	cleanBuckets            [8]atomic.Uint64
	snapshotCallbackCount   atomic.Uint64
	snapshotCallbackTotalUS atomic.Uint64
	snapshotCallbackBuckets [8]atomic.Uint64
	stepBuckets             [8]atomic.Uint64
	writerBuckets           [8]atomic.Uint64
}

var actorDurationBoundsUS = [...]uint64{250, 500, 1_000, 2_000, 5_000, 10_000, 25_000}

func (m *ActorMetrics) ObserveStep(cleanUS, totalUS, lateUS, worldAdvancedUS uint64) {
	m.steps.Add(1)
	m.stepCleanUS.Add(cleanUS)
	m.stepTotalUS.Add(totalUS)
	m.stepLateUS.Add(lateUS)
	m.worldAdvancedUS.Add(worldAdvancedUS)
	m.cleanBuckets[bucketIndex(actorDurationBoundsUS[:], cleanUS)].Add(1)
	m.stepBuckets[bucketIndex(actorDurationBoundsUS[:], totalUS)].Add(1)
}

func (m *ActorMetrics) ObserveStepSkipped(totalUS, lateUS uint64) {
	m.stepSkipped.Add(1)
	m.stepTotalUS.Add(totalUS)
	m.stepLateUS.Add(lateUS)
	m.stepBuckets[bucketIndex(actorDurationBoundsUS[:], totalUS)].Add(1)
}

func (m *ActorMetrics) ObserveSnapshotCallback(durationUS uint64) {
	m.snapshotCallbackCount.Add(1)
	m.snapshotCallbackTotalUS.Add(durationUS)
	m.snapshotCallbackBuckets[bucketIndex(actorDurationBoundsUS[:], durationUS)].Add(1)
}

func (m *ActorMetrics) ObserveInput(read, applied uint64) {
	m.inputsRead.Add(read)
	m.inputsApplied.Add(applied)
}

func (m *ActorMetrics) ObserveSnapshot(created, enqueued, dropped uint64) {
	m.snapshotCreated.Add(created)
	m.snapshotEnqueued.Add(enqueued)
	m.snapshotDropped.Add(dropped)
}

func (m *ActorMetrics) ObserveWriter(writeUS uint64, dropped bool) {
	m.writerCount.Add(1)
	m.writerTotalUS.Add(writeUS)
	m.writerBuckets[bucketIndex(actorDurationBoundsUS[:], writeUS)].Add(1)
	if dropped {
		m.writerDropped.Add(1)
	}
}

type ActorSnapshot struct {
	Steps                   uint64
	StepSkipped             uint64
	StepCleanUS             uint64
	StepTotalUS             uint64
	StepLateUS              uint64
	WorldAdvancedUS         uint64
	InputsRead              uint64
	InputsApplied           uint64
	SnapshotCreated         uint64
	SnapshotEnqueued        uint64
	SnapshotDropped         uint64
	WriterDropped           uint64
	WriterCount             uint64
	WriterTotalUS           uint64
	CleanBuckets            []uint64
	SnapshotCallbackCount   uint64
	SnapshotCallbackTotalUS uint64
	SnapshotCallbackBuckets []uint64
	StepBuckets             []uint64
	WriterBuckets           []uint64
}

func (m *ActorMetrics) Snapshot() ActorSnapshot {
	result := ActorSnapshot{
		Steps: m.steps.Load(), StepSkipped: m.stepSkipped.Load(), StepCleanUS: m.stepCleanUS.Load(), StepTotalUS: m.stepTotalUS.Load(), StepLateUS: m.stepLateUS.Load(), WorldAdvancedUS: m.worldAdvancedUS.Load(),
		InputsRead: m.inputsRead.Load(), InputsApplied: m.inputsApplied.Load(), SnapshotCreated: m.snapshotCreated.Load(), SnapshotEnqueued: m.snapshotEnqueued.Load(), SnapshotDropped: m.snapshotDropped.Load(), WriterDropped: m.writerDropped.Load(), WriterCount: m.writerCount.Load(), WriterTotalUS: m.writerTotalUS.Load(), SnapshotCallbackCount: m.snapshotCallbackCount.Load(), SnapshotCallbackTotalUS: m.snapshotCallbackTotalUS.Load(),
		StepBuckets: make([]uint64, len(m.stepBuckets)), CleanBuckets: make([]uint64, len(m.cleanBuckets)), WriterBuckets: make([]uint64, len(m.writerBuckets)), SnapshotCallbackBuckets: make([]uint64, len(m.snapshotCallbackBuckets)),
	}
	for index := range m.stepBuckets {
		result.StepBuckets[index] = m.stepBuckets[index].Load()
		result.CleanBuckets[index] = m.cleanBuckets[index].Load()
		result.WriterBuckets[index] = m.writerBuckets[index].Load()
		result.SnapshotCallbackBuckets[index] = m.snapshotCallbackBuckets[index].Load()
	}
	return result
}

func ActorDurationBoundsUS() []uint64 { return append([]uint64(nil), actorDurationBoundsUS[:]...) }

func bucketIndex(bounds []uint64, value uint64) int {
	for index, bound := range bounds {
		if value <= bound {
			return index
		}
	}
	return len(bounds)
}
