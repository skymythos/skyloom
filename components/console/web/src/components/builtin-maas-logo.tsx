import maasLogo from "../assets/maas-logo.svg";
import { cn } from "../lib/utils";

export function BuiltinMaaSLogo({ alt = "MaaS", className }: { alt?: string; className?: string }) {
  return <img src={maasLogo} alt={alt} width={32} height={32} className={cn("size-6 shrink-0 object-contain", className)} />;
}
