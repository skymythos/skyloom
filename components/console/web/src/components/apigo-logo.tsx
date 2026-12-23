import apigoLogo from "../assets/apigo-logo.png";
import { cn } from "../lib/utils";

export function ApiGoLogo({ alt = "ApiGo", className }: { alt?: string; className?: string }) {
  return <img src={apigoLogo} alt={alt} width={588} height={164} className={cn("h-5 w-auto shrink-0 object-contain", className)} />;
}
