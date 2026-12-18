import { ORDER_EVENT } from "./events";

export function emit(bus: { send(e: string): void }) {
  bus.send(ORDER_EVENT);
}
