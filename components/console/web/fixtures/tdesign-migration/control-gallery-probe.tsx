// 共享控件 token 收敛画廊：把 components/ui 的交互控件放在同一页，供 control-gallery-browser.mjs
// 测量圆角/高度/字体族是否落在 TDesign token 刻度上。渲染的是**真实共享控件**，不是 TDesign 原始组件。
// 构建：node fixtures/tdesign-migration/build-probes.mjs（样式由验收脚本注入 production CSS）
import { StrictMode, useState } from "react";
import { createRoot } from "react-dom/client";
import { ConsolePreferencesProvider } from "../../src/components/console-preferences";
import { Alert, AlertDescription, AlertTitle } from "../../src/components/ui/alert";
import { Badge } from "../../src/components/ui/badge";
import { Button } from "../../src/components/ui/button";
import { Checkbox } from "../../src/components/ui/checkbox";
import { ComboboxControl } from "../../src/components/ui/combobox";
import { Disclosure } from "../../src/components/ui/disclosure";
import { Empty, EmptyDescription, EmptyTitle } from "../../src/components/ui/empty";
import { FileUpload } from "../../src/components/ui/file-upload";
import { Input } from "../../src/components/ui/input";
import { MultiSelect } from "../../src/components/ui/multi-select";
import { RadioGroup, RadioGroupChoice, RadioGroupItem } from "../../src/components/ui/radio-group";
import { SelectControl } from "../../src/components/ui/select";
import { Skeleton } from "../../src/components/ui/skeleton";
import { Slider } from "../../src/components/ui/slider";
import { Switch } from "../../src/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../../src/components/ui/table";
import { Tabs, TabsList, TabsTrigger } from "../../src/components/ui/tabs";
import { Textarea } from "../../src/components/ui/textarea";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "../../src/components/ui/tooltip";

const params = new URLSearchParams(window.location.search);
const initialTheme = params.get("theme") === "dark" ? "dark" : "light";
const initialDensity = params.get("density") === "comfortable" ? "comfortable" : "compact";
document.documentElement.dataset.theme = initialTheme;
document.documentElement.setAttribute("theme-mode", initialTheme);
document.documentElement.dataset.density = initialDensity;

const OPTIONS = [
  { value: "alpha", label: "候选 alpha" },
  { value: "beta", label: "候选 beta", description: "带说明的候选" },
  { value: "gamma", label: "候选 gamma", disabled: true },
];

function Gallery() {
  const [text, setText] = useState("");
  const [select, setSelect] = useState("alpha");
  const [combo, setCombo] = useState("alpha");
  const [multi, setMulti] = useState<string[]>(["alpha"]);
  const [switched, setSwitched] = useState(false);
  const [checked, setChecked] = useState(true);
  const [radio, setRadio] = useState("alpha");
  const [slider, setSlider] = useState([40]);

  return (
    <TooltipProvider>
      <main className="min-h-dvh bg-background p-8 text-foreground">
        <h1 className="text-lg font-semibold">共享控件 token 收敛画廊</h1>

        <section data-gallery="button" className="mt-6 flex flex-wrap items-center gap-2">
          <Button>主要动作</Button>
          <Button variant="outline">次要动作</Button>
          <Button variant="ghost">幽灵动作</Button>
          <Button variant="destructive">危险动作</Button>
          <Button asChild><a href="#link">链接按钮</a></Button>
        </section>

        <section data-gallery="input" className="mt-6 flex w-96 flex-col gap-2">
          <Input aria-label="画廊输入" placeholder="普通输入" value={text} onChange={(event) => setText(event.target.value)} />
          <Textarea aria-label="画廊文本域" placeholder="普通文本域" rows={2} />
        </section>

        <section data-gallery="selector" className="mt-6 flex w-96 flex-col gap-2">
          <SelectControl ariaLabel="画廊单选" value={select} placeholder="请选择" options={OPTIONS} onChange={setSelect} />
          <ComboboxControl ariaLabel="画廊搜索单选" value={combo} placeholder="请选择" searchPlaceholder="搜索候选" emptyText="无匹配" options={OPTIONS.map(({ value, label }) => ({ value, label }))} onChange={setCombo} />
          <MultiSelect label="画廊多选" placeholder="请选择" options={OPTIONS.map(({ value, label }) => ({ value, label }))} value={multi} onValueChange={setMulti} display="tags" />
        </section>

        <section data-gallery="tabs" className="mt-6 flex flex-col gap-3">
          <Tabs value="alpha">
            <TabsList variant="segmented">
              <TabsTrigger variant="segmented" value="alpha">页签一</TabsTrigger>
              <TabsTrigger variant="segmented" value="beta">页签二</TabsTrigger>
            </TabsList>
          </Tabs>
          <Tabs value="alpha">
            <TabsList variant="underline">
              <TabsTrigger variant="underline" value="alpha">下划线一</TabsTrigger>
              <TabsTrigger variant="underline" value="beta">下划线二</TabsTrigger>
            </TabsList>
          </Tabs>
        </section>

        <section data-gallery="toggle" className="mt-6 flex flex-wrap items-center gap-4">
          <Switch aria-label="画廊开关" checked={switched} onCheckedChange={setSwitched} />
          <Checkbox aria-label="画廊勾选" checked={checked} onCheckedChange={(value) => setChecked(value === true)} />
          <RadioGroup aria-label="画廊单选组" value={radio} onValueChange={setRadio}>
            <RadioGroupItem value="alpha" aria-label="单选 alpha" />
            <RadioGroupItem value="beta" aria-label="单选 beta" />
          </RadioGroup>
          <RadioGroup aria-label="画廊选择项" value={radio} onValueChange={setRadio} className="w-64">
            <RadioGroupChoice value="alpha">选择项 alpha</RadioGroupChoice>
            <RadioGroupChoice value="beta">选择项 beta</RadioGroupChoice>
          </RadioGroup>
        </section>

        <section data-gallery="slider" className="mt-6 w-96">
          <Slider aria-label="画廊滑杆" value={slider} onValueChange={setSlider} marks step={20} />
        </section>

        <section data-gallery="feedback" className="mt-6 flex w-full max-w-3xl flex-col gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <Badge>默认徽标</Badge>
            <Badge tone="success">成功</Badge>
            <Badge tone="warning">警告</Badge>
          </div>
          <Alert>
            <AlertTitle>提示标题</AlertTitle>
            <AlertDescription>提示描述</AlertDescription>
          </Alert>
          <Empty>
            <EmptyTitle>空状态</EmptyTitle>
            <EmptyDescription>没有内容</EmptyDescription>
          </Empty>
          <Skeleton shape="rect" className="h-6 w-48" />
          <FileUpload ariaLabel="画廊上传" title="拖拽文件到此处" description="或点击选择文件" onFiles={() => undefined} />
        </section>

        <section data-gallery="disclosure" className="mt-6 w-full max-w-3xl">
          <Disclosure title="折叠分区" defaultOpen><p className="text-sm">折叠内容</p></Disclosure>
        </section>

        <section data-gallery="table" className="mt-6 w-full max-w-3xl">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>名称</TableHead>
                <TableHead>状态</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow>
                <TableCell>资源一</TableCell>
                <TableCell>可用</TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </section>

        <section data-gallery="tooltip" className="mt-6">
          <Tooltip defaultOpen>
            <TooltipTrigger asChild><Button variant="outline">提示触发器</Button></TooltipTrigger>
            <TooltipContent>提示内容</TooltipContent>
          </Tooltip>
        </section>
      </main>
    </TooltipProvider>
  );
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <ConsolePreferencesProvider>
      <Gallery />
    </ConsolePreferencesProvider>
  </StrictMode>,
);
