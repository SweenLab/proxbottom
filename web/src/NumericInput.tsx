import {useLayoutEffect,useRef,type ComponentPropsWithoutRef} from 'react'

type Props=Omit<ComponentPropsWithoutRef<'input'>,'type'|'inputMode'|'pattern'>

// A real text input avoids browser-native spinners and arrow-key increments
// while retaining whole-number and range validation on form submission.
export function NumericInput({min,max,onChange,value,...props}:Props){
 const ref=useRef<HTMLInputElement>(null)
 useLayoutEffect(()=>{
  const input=ref.current
  if(!input)return
  const raw=input.value
  const number=Number(raw)
  input.setCustomValidity(
   raw===''?'':
   !/^[0-9]+$/.test(raw)||!Number.isSafeInteger(number)?'Enter a whole number.':
   min!==undefined&&number<Number(min)?'Enter a value of at least '+min+'.':
   max!==undefined&&number>Number(max)?'Enter a value no greater than '+max+'.':''
  )
 },[value,min,max])
 return <input {...props} ref={ref} type="text" inputMode="numeric" pattern="[0-9]*" value={value} onChange={e=>{if(/^[0-9]*$/.test(e.target.value))onChange?.(e)}}/>
}
