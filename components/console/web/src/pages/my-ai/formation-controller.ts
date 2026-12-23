import { useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useSearchParams } from "react-router-dom";
import { createRequestId } from "../../lib/request-id";
import { adaptivePollInterval } from "../../lib/query-feedback";
import { colleagueQueryKey, type ColleagueApi, type ColleagueScope, type FormationSource, type LearningOperation, type Employee } from "../../store/colleague-store";
import { formationSettled } from "./formation-progress";

/** 已受理操作由 URL 标识恢复；同一次命令失败重试复用幂等键。 */
export function useFormationController(scope: ColleagueScope, api: ColleagueApi, initialTrainingEmployee?: Employee) {
  const [trainingEmployee] = useState(initialTrainingEmployee);
  const [params, setParams] = useSearchParams();
  const currentParams = useRef(params);
  currentParams.current = params;
  const operationId = params.get("operation") ?? "";
  const employeeId = trainingEmployee?.id ?? params.get("operationEmployee") ?? undefined;
  const [goal, setGoal] = useState("");
  const [selected, setSelected] = useState<FormationSource[]>([]);
  const [accepted, setAccepted] = useState<LearningOperation>();
  const queryClient = useQueryClient();
  const submitting = useRef(false);
  const active = useRef(true);
  useEffect(() => { active.current = true; return () => { active.current = false; }; }, []);
  const [writing, setWriting] = useState(false);
  const formKey = useMemo(createRequestId, [goal, selected]);
  const queryKey = colleagueQueryKey(scope, "formation", employeeId, operationId);
  const query = useQuery({
    queryKey,
    queryFn: ({ signal }) => api.learning({ ...scope, operationId, employeeId }, signal),
    enabled: Boolean(operationId) && !writing,
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: 2_000, maxMs: 20_000, when: query => !writing && !(query.state.data && formationSettled(query.state.data)) }),
  });
  const operation = query.data ?? (accepted?.id === operationId ? accepted : undefined);
  // 已受理操作以服务端训练标识为准，旧链接和人为改写参数不改变操作语义。
  useEffect(() => {
    if (!operation) return;
    const next = new URLSearchParams(params);
    if (operation.training && operation.employeeId) {
      next.set("train", operation.employeeId);
      next.set("operationEmployee", operation.employeeId);
      next.delete("create");
    } else if (!operation.training) {
      next.delete("train");
      next.set("create", "experience");
    }
    if (next.toString() !== params.toString()) setParams(next, { replace: true });
  }, [operation, params, setParams]);
  const commandKey = useMemo(createRequestId, [operation?.id, operation?.revision]);
  async function receive(value: LearningOperation) {
    await queryClient.cancelQueries({ queryKey: colleagueQueryKey(scope, "formation", value.employeeId ?? trainingEmployee?.id, value.id) });
    setAccepted(value);
    queryClient.setQueryData(colleagueQueryKey(scope, "formation", value.employeeId ?? trainingEmployee?.id, value.id), value);
    void queryClient.invalidateQueries({ queryKey: colleagueQueryKey(scope) });
    if (!active.current) return;
    const next = new URLSearchParams(currentParams.current);
    next.set("section", "employees");
    if (trainingEmployee) next.delete("create"); else next.set("create", "experience");
    next.set("operation", value.id);
    if (trainingEmployee) next.set("train", trainingEmployee.id);
    if (value.employeeId || trainingEmployee) next.set("operationEmployee", value.employeeId ?? trainingEmployee!.id);
    else next.delete("operationEmployee");
    setParams(next, { replace: true });
  }
  const analysis = useMutation({
    mutationFn: () => api.form({ ...scope, goal: goal.trim(), ...(trainingEmployee ? { employeeId: trainingEmployee.id, training: true, expectedEmployeeRevision: trainingEmployee.revision } : {}), requireConfirmation: true, experienceRefs: selected.map(({ employeeId, entryId, revision }) => ({ employeeId, entryId, revision })), idempotencyKey: formKey }),
    onSuccess: receive,
    onSettled: () => { submitting.current = false; setWriting(false); },
  });
  const command = useMutation({
    onMutate: () => queryClient.cancelQueries({ queryKey }),
    mutationFn: () => {
      const input = { ...scope, operationId: operation!.id, employeeId: operation!.employeeId ?? trainingEmployee?.id, expectedRevision: operation!.revision, idempotencyKey: commandKey };
      return operation!.status === "awaiting_confirmation" ? api.confirmFormation!(input) : api.retry(input);
    },
    onSuccess: receive,
    onSettled: () => { submitting.current = false; setWriting(false); },
  });
  function submit(action: () => void) {
    if (submitting.current) return;
    submitting.current = true;
    setWriting(true);
    action();
  }
  async function reselect() {
    if (!operation || submitting.current) return;
    await queryClient.cancelQueries({ queryKey });
    queryClient.removeQueries({ queryKey, exact: true });
    queryClient.removeQueries({ queryKey: colleagueQueryKey(scope, "formation-sources") });
    setGoal(operation.goal);
    setSelected([]);
    setAccepted(undefined);
    analysis.reset();
    command.reset();
    setParams({ section: "employees", ...(trainingEmployee ? { train: trainingEmployee.id } : { create: "experience" }) }, { replace: true });
  }
  const canReselect = operation && operation.phase !== "creation" && !operation.outputs.length && ["pending", "running", "waiting_source", "awaiting_confirmation", "needs_validation", "failed"].includes(operation.status);
  const busy = analysis.isPending || command.isPending;
  return { goal, setGoal, selected, setSelected, operationId, query, operation, analysis, command, busy, submit, reselect, canReselect };
}
