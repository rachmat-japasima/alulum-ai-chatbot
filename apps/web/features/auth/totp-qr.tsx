"use client";

import { useEffect, useState } from "react";
import Image from "next/image";
import QRCode from "qrcode";

/**
 * Local-only QR encoding of the enrollment URI. No network request or
 * third-party image service is involved; the URI stays in component state.
 */
export function TotpQr({ totpURI, alt }: { totpURI: string; alt: string }) {
  const [dataUrl, setDataUrl] = useState<string | null>(null);

  useEffect(() => {
    let active = true;
    QRCode.toDataURL(totpURI, {
      errorCorrectionLevel: "M",
      margin: 4,
      width: 220,
      color: { dark: "#111827", light: "#ffffff" },
    })
      .then((url) => {
        if (active) setDataUrl(url);
      })
      .catch(() => {
        if (active) setDataUrl(null);
      });
    return () => {
      active = false;
    };
  }, [totpURI]);

  if (!dataUrl) {
    return (
      <div
        role="status"
        className="flex size-[220px] items-center justify-center rounded-lg border bg-white text-xs text-slate-600"
      >
        Menyiapkan kode QR...
      </div>
    );
  }

  return (
    <Image
      src={dataUrl}
      alt={alt}
      width={220}
      height={220}
      unoptimized
      className="size-[220px] rounded-lg border bg-white p-1"
    />
  );
}
