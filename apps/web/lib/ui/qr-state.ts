export type QrViewState =
  | { status: "loading" }
  | { status: "ready"; dataUrl: string }
  | { status: "error" };

export const INITIAL_QR_STATE: QrViewState = { status: "loading" };

export function qrLoaded(dataUrl: string): QrViewState {
  return dataUrl
    ? { status: "ready", dataUrl }
    : { status: "error" };
}

export function qrFailed(): QrViewState {
  return { status: "error" };
}
