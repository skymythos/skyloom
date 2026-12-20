import { File } from "lucide-react";
import { cn } from "../lib/utils";
import markdown from "../assets/file-icons/markdown.svg";
import python from "../assets/file-icons/python.svg";
import go from "../assets/file-icons/go.svg";
import json from "../assets/file-icons/json.svg";
import yaml from "../assets/file-icons/yaml.svg";
import javascript from "../assets/file-icons/javascript.svg";
import typescript from "../assets/file-icons/typescript.svg";
import react from "../assets/file-icons/react.svg";
import shell from "../assets/file-icons/console.svg";
import docker from "../assets/file-icons/docker.svg";
import git from "../assets/file-icons/git.svg";
import settings from "../assets/file-icons/settings.svg";
import html from "../assets/file-icons/html.svg";
import css from "../assets/file-icons/css.svg";
import scss from "../assets/file-icons/sass.svg";
import vue from "../assets/file-icons/vue.svg";
import svelte from "../assets/file-icons/svelte.svg";
import rust from "../assets/file-icons/rust.svg";
import java from "../assets/file-icons/java.svg";
import c from "../assets/file-icons/c.svg";
import cpp from "../assets/file-icons/cpp.svg";
import csharp from "../assets/file-icons/csharp.svg";
import ruby from "../assets/file-icons/ruby.svg";
import php from "../assets/file-icons/php.svg";
import swift from "../assets/file-icons/swift.svg";
import kotlin from "../assets/file-icons/kotlin.svg";
import sql from "../assets/file-icons/database.svg";
import graphql from "../assets/file-icons/graphql.svg";
import xml from "../assets/file-icons/xml.svg";
import image from "../assets/file-icons/image.svg";
import pdf from "../assets/file-icons/pdf.svg";
import archive from "../assets/file-icons/zip.svg";
import text from "../assets/file-icons/document.svg";

const icons = { markdown, python, go, json, yaml, javascript, typescript, react, shell, docker, git, settings, html, css, scss, vue, svelte, rust, java, c, cpp, csharp, ruby, php, swift, kotlin, sql, graphql, xml, image, pdf, archive, text };
type FileIconType = keyof typeof icons;

const extensions = new Map<string, FileIconType>([
  ...associate("markdown", "md mdx markdown"),
  ...associate("python", "py pyi pyw"),
  ...associate("go", "go"),
  ...associate("json", "json jsonc json5"),
  ...associate("yaml", "yaml yml"),
  ...associate("javascript", "js mjs cjs"),
  ...associate("typescript", "ts mts cts"),
  ...associate("react", "jsx tsx"),
  ...associate("shell", "sh bash zsh fish"),
  ...associate("settings", "toml ini conf cfg properties"),
  ...associate("html", "html htm"),
  ...associate("css", "css"),
  ...associate("scss", "scss sass"),
  ...associate("vue", "vue"),
  ...associate("svelte", "svelte"),
  ...associate("rust", "rs"),
  ...associate("java", "java"),
  ...associate("c", "c h"),
  ...associate("cpp", "cpp cc cxx hpp hh hxx"),
  ...associate("csharp", "cs"),
  ...associate("ruby", "rb erb"),
  ...associate("php", "php"),
  ...associate("swift", "swift"),
  ...associate("kotlin", "kt kts"),
  ...associate("sql", "sql"),
  ...associate("graphql", "graphql gql"),
  ...associate("xml", "xml xsl xsd"),
  ...associate("image", "svg png jpg jpeg gif webp avif ico bmp"),
  ...associate("pdf", "pdf"),
  ...associate("archive", "zip tar gz tgz bz2 xz 7z rar"),
  ...associate("text", "txt log csv tsv"),
]);

const filenames = new Map<string, FileIconType>([
  ...associate("go", "go.mod go.sum go.work go.work.sum"),
  ...associate("git", ".gitignore .gitattributes .gitmodules .gitkeep"),
  ...associate("shell", "makefile gnumakefile .bashrc .bash_profile .zshrc .profile"),
  ...associate("docker", "dockerfile containerfile .dockerignore"),
  ...associate("settings", ".env .editorconfig .npmrc .yarnrc"),
]);

function associate(type: FileIconType, names: string): Array<[string, FileIconType]> {
  return names.split(" ").map((name) => [name, type]);
}

function resolveFileIcon(path: string): FileIconType | undefined {
  const name = path.split(/[\\/]/).at(-1)?.toLowerCase() ?? "";
  const exact = filenames.get(name);
  if (exact) return exact;
  if (name.startsWith("dockerfile.") || name.startsWith("containerfile.")) return "docker";
  if (name.startsWith(".env.")) return "settings";
  const dot = name.lastIndexOf(".");
  return dot > 0 ? extensions.get(name.slice(dot + 1)) : undefined;
}

/** 只识别文件外观；预览和编辑能力仍由服务端文件元数据决定。 */
export function FileTypeIcon({ path, className }: { path: string; className?: string }) {
  const type = resolveFileIcon(path);
  const classes = cn("size-4 shrink-0 object-contain", className);
  return type
    ? <img src={icons[type]} alt="" aria-hidden="true" draggable={false} data-file-icon={type} className={classes} />
    : <File aria-hidden="true" data-file-icon="file" className={cn(classes, "text-muted-foreground")} />;
}
