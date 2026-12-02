import { MouseSensor, TouchSensor, useSensor, useSensors } from "@dnd-kit/core";

function isControl(target: EventTarget | null) {
  return target instanceof Element && target.closest("[data-no-drag]") !== null;
}

class TabMouseSensor extends MouseSensor {
  static activators: typeof MouseSensor.activators = MouseSensor.activators.map(
    (activator) => ({
      ...activator,
      handler: (event, options) =>
        !isControl(event.target) && activator.handler(event, options),
    }),
  );
}

class TabTouchSensor extends TouchSensor {
  static activators: typeof TouchSensor.activators = TouchSensor.activators.map(
    (activator) => ({
      ...activator,
      handler: (event, options) =>
        !isControl(event.target) && activator.handler(event, options),
    }),
  );
}

export function useTabDragSensors() {
  return useSensors(
    useSensor(TabMouseSensor, { activationConstraint: { distance: 6 } }),
    useSensor(TabTouchSensor, {
      activationConstraint: { delay: 250, tolerance: 5 },
    }),
  );
}
