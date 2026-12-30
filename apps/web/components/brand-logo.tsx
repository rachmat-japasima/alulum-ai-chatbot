import Image from "next/image";
import { cn } from "@/lib/utils";

type BrandLogoProps = {
  variant: "horizontal" | "emblem";
  /** `auto` follows the active theme; `dark` is for the always-dark sidebar. */
  theme?: "auto" | "dark";
  alt?: string;
  className?: string;
  priority?: boolean;
};

const dimensions = {
  horizontal: { width: 860, height: 306 },
  emblem: { width: 425, height: 425 },
} as const;

export function BrandLogo({
  variant,
  theme = "auto",
  alt = "Al-Ulum Terpadu",
  className,
  priority = false,
}: BrandLogoProps) {
  const size = dimensions[variant];
  const base = `/brand/logo-${variant}`;
  const sizing =
    variant === "horizontal"
      ? "h-9 w-auto sm:h-10"
      : "size-9 sm:size-10";

  if (theme === "dark") {
    return (
      <Image
        src={`${base}-dark.svg`}
        alt={alt}
        width={size.width}
        height={size.height}
        unoptimized
        priority={priority}
        className={cn(sizing, className)}
      />
    );
  }

  return (
    <>
      <Image
        src={`${base}.svg`}
        alt={alt}
        width={size.width}
        height={size.height}
        unoptimized
        priority={priority}
        className={cn(sizing, "brand-logo-light", className)}
      />
      <Image
        src={`${base}-dark.svg`}
        alt={alt}
        width={size.width}
        height={size.height}
        unoptimized
        priority={priority}
        className={cn(sizing, "brand-logo-dark", className)}
      />
    </>
  );
}
