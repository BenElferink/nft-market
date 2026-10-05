declare module "ws" {
  import { EventEmitter } from "node:events";

  class WebSocket extends EventEmitter {
    constructor(url: string, options?: { headers?: Record<string, string> });
    send(data: string): void;
    close(): void;
    terminate(): void;
    once(event: "open", listener: () => void): this;
    once(event: "error", listener: (error: Error) => void): this;
    on(event: "message", listener: (data: WebSocket.RawData) => void): this;
    on(event: "close", listener: () => void): this;
  }

  namespace WebSocket {
    type RawData = Buffer | ArrayBuffer | Buffer[];
  }

  export default WebSocket;
}
