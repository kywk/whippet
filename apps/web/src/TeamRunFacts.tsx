import type { RunTeam } from './aiTeamTypes';
import { SUPERVISOR_REASON_LABELS } from './types';

export function TeamRunFacts({ team, supervisorName }: { team?: RunTeam; supervisorName?: string }) {
  const attempt = team?.attempt;
  if (!attempt) return null;
  return <div className="team-run-facts">
    <span title={attempt.supervisorId}>原主管 {supervisorName ?? <code className="identifier">{attempt.supervisorId}</code>}</span>
    <span>執行時指派版本 {attempt.assignmentVersion}</span>
    {team.reclaimed !== null ? <span>{team.reclaimed ? '執行資源已回收' : '執行資源尚占用'}</span> : null}
    {team.cancellation?.state === 'requested' ? <span>已要求取消，等待確認。</span> : null}
    {team.reason && !(team.reason === 'cancel_requested' && team.cancellation?.state === 'requested')
      ? <span>{SUPERVISOR_REASON_LABELS[team.reason]}</span> : null}
  </div>;
}
