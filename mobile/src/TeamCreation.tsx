import { useCallback, useEffect, useState } from 'react'
import { Modal } from 'react-native'
import { MobileTeamSetup, TeamDefinitionLibrary } from './TeamDefinitions'
import { availableTeams, type Engine, type Team } from '../../frontend/src/team/types'
import type { Controller } from './api'
import { Hint } from './ui'
import { useLocale } from './locale'

// Global sidebar actions open their destination directly, over the current workspace.
export function TeamCreation({ action, api, topInset, selectedTeamId, onClose, onOpenTeam }: {
  action: 'create' | 'definitions'; api: Controller; topInset: number; selectedTeamId: string
  onClose: () => void; onOpenTeam: (id: string) => void
}) {
  const {t} = useLocale()
  const request = useCallback(<T,>(path:string,options?:RequestInit)=>api.request<T>(path,options),[api])
  const [engines,setEngines] = useState<Engine[]>([]), [teams,setTeams] = useState<Team[]>([]), [error,setError] = useState('')
  useEffect(() => {
    let closed = false
    void request<{engines:Engine[]}>('/v1/teams/engines').then(result=>{if(!closed)setEngines(result.engines)}).catch(()=>{if(!closed)setError(t('Could not load teams.'))})
    if(action==='definitions')void request<{teams:Team[]}>('/v1/teams').then(result=>{if(!closed)setTeams(availableTeams(result.teams))}).catch(()=>{if(!closed)setError(t('Could not load teams.'))})
    return () => {closed=true}
  }, [action,request,t])
  if(action==='create')return <MobileTeamSetup mode={{kind:'create'}} request={request} engines={engines} onClose={onClose} onSaved={id=>{if(id)onOpenTeam(id);else onClose()}} extra={<Hint error>{error}</Hint>}/>
  return <Modal visible animationType="slide" presentationStyle="fullScreen" onRequestClose={onClose} supportedOrientations={['portrait','landscape']}>
    <TeamDefinitionLibrary request={request} topInset={topInset} teams={teams} engines={engines} initialTeamId={selectedTeamId} onOpenTeam={onOpenTeam} onBack={onClose}/>
    <Hint error>{error}</Hint>
  </Modal>
}
