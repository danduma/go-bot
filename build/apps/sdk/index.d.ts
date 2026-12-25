import type { CSSProperties, ReactNode } from 'react'
export type AssetReference = {assetId: string}
export type Upload = {id:string;name:string;mime:string;bytes:number;status:'processing'|'ready'|'failed';error?:string;hasThumbnail:boolean;hasPlayback:boolean}
export type RecordValue = Record<string, unknown>
export type AppRecord<T extends RecordValue = RecordValue> = {collection:string;id:string;value:T;deleted:boolean;position:number;updatedAt:string}
export type RecordOptions = {where?:Record<string,unknown>;orderBy?:string;limit?:number;offset?:number}
export type RecordStatus = {pending:number;error?:string;approval?:unknown}
export interface Collection<T extends RecordValue = RecordValue> {
 put(value:Partial<T>, id?:string):Promise<AppRecord<T>>
 patch(id:string,value:Partial<T>):Promise<AppRecord<T>>
 get(id:string):Promise<AppRecord<T>>
 list(options?:RecordOptions):Promise<AppRecord<T>[]>
 delete(id:string):Promise<AppRecord<T>>
 watch(options:RecordOptions,listener:(rows:AppRecord<T>[])=>void,onError?:(error:Error)=>void):()=>void
}
export type RecordChange = {changeId?:string;collection:string} & ({operation:'put';id?:string;value:RecordValue}|{operation:'patch';id:string;value:RecordValue}|{operation:'delete';id:string})
export interface Records {
 write(changes:RecordChange[]):Promise<AppRecord[]>
 collection<T extends RecordValue = RecordValue>(name:string):Collection<T>
 collections():Promise<string[]>
 status():Promise<RecordStatus>
 watchStatus(listener:(status:RecordStatus)=>void,onError?:(error:Error)=>void):()=>void
}
export type FetchOptions = RequestInit & {key?:string}
export type FetchPending = {pending:true;approval:unknown}
export interface AppSDK {
 fetch(input:string|URL|Request,options?:FetchOptions):Promise<Response|FetchPending>
 ask<T=unknown>(prompt:string,schema:Record<string,unknown>):Promise<T>
 records: Records
 db: Records
 newId():string
 subscribe(listener:(state:{sequence:string;dataUpdatedAt:string})=>void):()=>void
 assets:{pick(options?:{kind?:'image'|'video'|'file'}):Promise<AssetReference|null>;url(ref:AssetReference|string,variant?:'original'|'thumbnail'|'playback'):string;get(ref:AssetReference|string):Promise<Upload>;retry(ref:AssetReference|string):Promise<Upload>;open(ref:AssetReference|string):Promise<void>;download(ref:AssetReference|string):Promise<void>}
}
export const app:AppSDK
export function AppImage(props:{asset:AssetReference|string;alt?:string;style?:CSSProperties;[key:string]:unknown}):ReactNode
export function AppVideo(props:{asset:AssetReference|string;style?:CSSProperties;[key:string]:unknown}):ReactNode
export function AppFile(props:{asset:AssetReference|string;children?:ReactNode;[key:string]:unknown}):ReactNode
