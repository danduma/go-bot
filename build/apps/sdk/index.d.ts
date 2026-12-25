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
export type AppEnvironment = {
 dark:boolean
 colors:Record<'canvas'|'surface'|'raised'|'ink'|'muted'|'line'|'accent'|'accentSoft'|'button'|'buttonText'|'danger'|'dangerSoft',string>
 safeArea:{top:number;right:number;bottom:number;left:number}
 textScale:number
 language:string
 reducedMotion:boolean
}
export type AppButton = {id:string;label:string;icon?:'add'|'calendar'|'check'|'edit'|'filter'|'more'|'refresh'|'search'|'settings'|'share';disabled?:boolean;onPress:()=>void}
export type AppQuestion = {title:string;text?:string;confirm?:string;cancel?:string;danger?:boolean}
/** Drawn by Kami around the page. None of it approves anything in Kami. */
export interface AppUI {
 setTitle(title:string):void
 /** At most three. A new list replaces the old one. */
 setButtons(buttons:AppButton[]):void
 /** Call the returned function on the app's first screen. Returning false lets Kami leave the app, and so does no answer within 500 ms. Time in which a question of `ui` is open does not count. */
 onBack(handler:()=>boolean|void|Promise<boolean|void>):()=>void
 message(text:string):void
 alert(question:string|{title:string;text?:string;confirm?:string}):Promise<null>
 confirm(question:string|AppQuestion):Promise<boolean>
 prompt(question:string|(AppQuestion&{value?:string;placeholder?:string})):Promise<string|null>
 sheet(options:{title?:string;text?:string;cancel?:string;items:{id:string;label:string;danger?:boolean}[]}):Promise<string|null>
 /** Only https. Kami shows the address and asks first. */
 open(url:string):Promise<boolean>
}
export interface AppSDK {
 readonly environment:AppEnvironment
 watchEnvironment(listener:(environment:AppEnvironment)=>void):()=>void
 ui:AppUI
 /** Uncaught errors are reported by themselves. */
 reportError(error:unknown,options?:{detail?:string}):void
 fetch(input:string|URL|Request,options?:FetchOptions):Promise<Response|FetchPending>
 ask<T=unknown>(prompt:string,schema:Record<string,unknown>):Promise<T>
 /** The live line under the app's icon in Kami, at most 40 characters. An empty text removes it. */
 tile:{set(text:string):Promise<void>}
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
