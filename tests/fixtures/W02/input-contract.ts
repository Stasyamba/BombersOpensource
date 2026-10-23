export const inputContract = {
  actions: ['bomb', 'item', 'next-item'],
  directions: ['up', 'down', 'left', 'right'],
  keyboard: {
    directions: {
      ArrowDown: 'down',
      ArrowLeft: 'left',
      ArrowRight: 'right',
      ArrowUp: 'up',
      KeyA: 'left',
      KeyD: 'right',
      KeyS: 'down',
      KeyW: 'up',
    },
    actions: {
      KeyX: 'item',
      KeyZ: 'next-item',
      Space: 'bomb',
    },
  },
  controlAttributes: {
    action: 'data-input-action',
    direction: 'data-input-direction',
  },
  limits: {
    simultaneousDirections: 2,
  },
} as const
