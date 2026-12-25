import type { CSSProperties, ReactNode } from 'react'
export type AssetReference = {assetId: string}
export type Upload = {id:string;name:string;mime:string;bytes:number;status:'processing'|'ready'|'failed';error?:string;hasThumbnail:boolean;hasPlayback:boolean}
export interface AppSDK {
 data: {read():Promise<{value:Record<string,any>;updatedAt:string;revision:number}>;write(value:Record<string,any>):Promise<{value:Record<string,any>;updatedAt:string;revision:number}>}
 newId():string
 subscribe(listener:(state:{sequence:string;dataUpdatedAt:string})=>void):()=>void
 assets:{pick(options?:{kind?:'image'|'video'|'file'}):Promise<AssetReference|null>;url(ref:AssetReference|string,variant?:'original'|'thumbnail'|'playback'):string;get(ref:AssetReference|string):Promise<Upload>;retry(ref:AssetReference|string):Promise<Upload>;open(ref:AssetReference|string):Promise<void>;download(ref:AssetReference|string):Promise<void>}
}
export const app:AppSDK
export function AppImage(props:{asset:AssetReference|string;alt?:string;style?:CSSProperties;[key:string]:unknown}):ReactNode
export function AppVideo(props:{asset:AssetReference|string;style?:CSSProperties;[key:string]:unknown}):ReactNode
export function AppFile(props:{asset:AssetReference|string;children?:ReactNode;[key:string]:unknown}):ReactNode
