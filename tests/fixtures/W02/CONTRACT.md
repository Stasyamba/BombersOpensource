# W02 input-control contract

`InputControls` receives parameterized `keyboard`, `controls`, `lifecycle`, and `visibility` targets plus `onDirectionChange(direction | null)` and `onAction(action)` callbacks. It does not own a game screen, world state, transport, prediction, or control layout.

- `Arrow*` and `WASD` are equal aliases for `up`, `down`, `left`, and `right`; all eight physical codes are accepted. At most two direction holds are tracked. The later of two holds wins, releasing it restores the other, and a third is ignored until a slot is freed. Two aliases for the same direction are separate holds: releasing one keeps that direction active until the other is released.
- `Space`, `X`, and `Z` emit `bomb`, `item`, and `next-item` only for a new press. Keyboard repeat and a still-active action pointer do not emit another action.
- A focused input, textarea, or contenteditable target consumes keyboard text locally. Entering any of these fields clears an already-held game direction and pressed action state exactly once; its keyup does not replay or retain that state. After focus returns, the first new direction or action press is accepted. `blur`, `visibilitychange`, `pointercancel`, and resize/orientation relayout also clear applicable holds; pointer cancellation or relayout releases its control's capture.
- Direction controls use `data-input-direction`; action controls use `data-input-action`. The active pointer is captured by the control. A direction pointer and an action pointer are independent; moving the direction pointer changes its direction.
- Arena clicks are outside this component's command bindings: they emit neither direction nor action and cannot mean remote bomb placement or pathfinding.
- `dispose()` detaches every listener, releases any captured pointer, and clears local holds. If an effective direction is active, it emits exactly one final `onDirectionChange(null)`; a repeated `dispose()` and every later keyboard, pointer, focus, visibility, or resize event emit no callbacks.

The W02-C owner replaces the compile-only `web/src/input/InputControls.ts` handoff with this behavior. Visual placement, sizing, hidden-control handling, and actual game UI selection await G-UI and later UI work.
