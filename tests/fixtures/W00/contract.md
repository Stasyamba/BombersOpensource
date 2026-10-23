# W00: public contract for shared UI primitives

This fixture fixes the interface between W00-T and W00-C. It implements no
game rule, networking, session lifecycle, renderer, or screen flow.

## Theme foundation

`web/src/ui/theme/foundation.css` is the one CSS-custom-property foundation
for the shared primitives. It must define the accepted dark roles with sRGB
fallback followed by OKLCH values:

| Role | variable | fallback | OKLCH |
| --- | --- | --- | --- |
| background | `--ui-bg` | `#151b24` | `0.21 0.018 255` |
| panel | `--ui-surface` | `#222b36` | `0.27 0.018 255` |
| foreground | `--ui-fg` | `#ecece6` | `0.94 0.006 100` |
| muted text | `--ui-muted` | `#a4adba` | `0.74 0.02 245` |
| border | `--ui-border` | `#4b5869` | `0.45 0.025 255` |
| control border | `--ui-control-border` | `#6c7787` | `0.57 0.025 255` |
| primary action | `--ui-accent` | `#efbd39` | `0.82 0.16 85` |
| primary action text | `--ui-accent-fg` | `#151b24` | `0.21 0.018 255` |
| success | `--ui-success` | `#86cf89` | `0.79 0.13 145` |
| error | `--ui-error` | `#f58a82` | `0.76 0.15 25` |

It defines `--ui-space: 4px`, radii `4px` and `8px`, PT Sans as body type,
Russo One as display type, and tabular numerals. The three font faces use
local URLs for the approved Russo One regular and PT Sans regular/bold TTFs;
they must not issue a network URL. Motion is restricted to `transform` and
`opacity`, up to 120 ms, and reduced motion disables it.

The semantic role is observable on the primitive itself: a primary
`ActionButton` has accent background, accent foreground, and accent border;
`Panel` has surface background and ordinary border; `TextField` has background,
foreground, and control border; an error `FeedbackState` has surface background
and error foreground. Each of these foreground/background pairs has at least
4.5:1 contrast. These are role mappings from the accepted token table, not a
separate visual direction.

## Component inputs and outputs

All primitive state comes from explicit props. `ActionButton` emits only
`onPress`; `TextField` emits only `onValueChange`; the optional action in
`FeedbackState` emits only its supplied `onPress`. A primitive does not open a
WebSocket, call `fetch`, create a session, or read/write storage as part of
rendering or activation.

| Primitive | Required props | Conditional props | Observable result |
| --- | --- | --- | --- |
| `ActionButton` | `id`, `label`, `onPress` | `disabled`, `disabledReason`, `busy` | Native button. An enabled activation calls `onPress` once. `disabled` requires visible, associated `disabledReason` and blocks `onPress`. `busy` sets `aria-busy`, exposes visible text `Загрузка…`, and also blocks `onPress`. |
| `TextField` | `id`, `label`, `value`, `onValueChange` | `error`, `disabled`, `disabledReason`, `type` | Native labelled input with a visible `<label>`. Input emits its new string. `error`/refusal text is linked with `aria-describedby`; error is programmatically exposed. A disabled field exposes its supplied refusal, keeps the declared type, and does not emit `onValueChange`. |
| `Panel` | `children` | `id`, `title` | Named section when a title is supplied; it does not add global state. |
| `FeedbackState` | `id`, `kind`, `title`, `message` | `action` | `error`, `loading`, and `empty` have text and a semantic status. Its action remains available with its supplied label and handler. |

Tests locate titles and actions by their public roles, supplied names, text, and
explicit `id` props. A particular heading level and an implementation-generated
ID for `FeedbackState.action` are not part of this contract.

All controls retain a visible keyboard focus indication, use a minimum target
of 44 by 44 CSS px, and do not rely on color alone for an error/disabled
reason. At an actual 320 by 568 CSS-pixel browser viewport, and at a 256 by 454
CSS-pixel layout viewport used as the automated reflow equivalent of
125-percent scaling, the primary action and its refusal explanation remain
visible within all four viewport edges. This layout-viewport change checks
reflow but is not evidence that browser-UI zoom itself was operated. Chrome
DevTools Protocol page scaling is retained only as a non-gating calibration of
phone-pinch-like visual scaling without reflow; it is not browser-UI zoom or
physical-phone evidence.

## Test boundaries

The browser suite uses real Playwright mouse and keyboard actions. Its touch
positive control runs in a `hasTouch` browser-emulated context and uses native
`page.touchscreen.tap`, asserting Chrome's pointerdown/pointerup/click
sequence and one activation. This remains browser emulation; multi-touch and
real-device ergonomics remain outside W00-T. The harness has these native
controls so a broken adapter cannot make the intentionally incomplete W00
stubs appear to prove behavior.

The 320 by 568 component geometry case uses
`viewport-consumer.harness.html`: a minimal auto-width consumer panel containing
only the primary action and its refusal state. The all-state gallery and native
auto-width viewport calibration remain in `shared-components.harness.html`, so
their unrelated height cannot decide the component geometry result. Independent
motion and border calibrations exercise both accepted and deliberately invalid
computed styles before the intentionally incomplete component anchors produce
RED. Motion calibration includes shorter transition-duration and delay lists;
the checker repeats them across the computed property list using CSS cyclic
list matching.

Runtime K03 guards reject a primitive's `fetch`, `XMLHttpRequest`,
`WebSocket`, `EventSource`, `sendBeacon`, cookie, IndexedDB, local-storage, or
session-storage access. They observe main-frame navigation after the harness
has loaded. Local same-origin TTF font responses are explicitly allowed and
are tested separately. Source imports in `web/src/ui/shared` may not cross
into a `session`, `net`, or `transport` module.
