"use client";

import { useEffect, useState } from "react";
import Image from "next/image";
import QRCode from "qrcode";
import {
  INITIAL_QR_STATE,
  qrFailed,
  qrLoaded,
  type QrViewState,
} from "@/lib/ui/qr-state";

/**
 * Local-only QR encoding of the enrollment URI. No network request or
 * third-party image service is involved; the URI stays in component state.
 */
export function TotpQr({ totpURI, alt }: { totpURI: string; alt: string }) {
  const [state, setState] = useState<QrViewState>(INITIAL_QR_STATE);

  useEffect(() => {
    let active = true;
    QRCode.toDataURL(totpURI, {
      errorCorrectionLevel: "M",
      margin: 4,
      width: 220,
      color: { dark: "#111827", light: "#ffffff" },
    })
      .then((url) => {
        if (active) setState(qrLoaded(url));
      })
      .catch(() => {
        if (active) setState(qrFailed());
      });
    return () => {
      active = false;
    };
  }, [totpURI]);

  if (state.status === "loading") {
    return (
      <div
        role="status"
        className="flex size-[220px] items-center justify-center rounded-lg border bg-white text-xs text-slate-600"
      >
        Menyiapkan kode QR...
      </div>
    );
  }

  if (state.status === "error") {
    return (
      <div
        role="alert"
        data-testid="totp-qr-error"
        className="flex size-[220px] flex-col items-center justify-center gap-1 rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-center text-xs text-destructive"
      >
        <span className="font-medium">Kode QR tidak dapat dibuat.</span>
        <span>Gunakan kunci setup manual di samping.</span>
      </div>
    );
  }

  return (
    <Image
      src={state.dataUrl}
      alt={alt}
      width={220}
      height={220}
      unoptimized
      className="size-[220px] rounded-lg border bg-white p-1"
    />
  );
}
