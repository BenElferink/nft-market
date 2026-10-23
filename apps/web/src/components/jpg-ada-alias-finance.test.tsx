import {cleanup,render,screen} from "@testing-library/react";
import {afterEach,describe,expect,it} from "vitest";
import {jpgAdaAliasFixture} from "../../../../packages/tx/test-fixtures/jpg-ada-alias";
import {breakdownLines,FeeBreakdown} from "./fee-breakdown";
afterEach(cleanup);
describe("JPG ADA-only alias confirmation",()=>{
 it.each([{},{paired:true},{secondKey:true},{paired:true,secondKey:true,wildcard:true},{paired:true,sameAddress:true,wildcard:true}])("shows residual plus original aliased incoming once $paired $secondKey",options=>{
  const f=jpgAdaAliasFixture(options),p=f.prepared(),network="200000",min=p.settlement.minimumFunding;
  expect(breakdownLines(f.intent).received).toBe(92000000n);
  expect(breakdownLines(p.intent,network)).toMatchObject({received:92000000n,total:min+200000n});
  render(<FeeBreakdown intent={p.intent} networkFeeLovelace={network} collapsible={false}/>);
  expect(screen.getByTestId("tx-breakdown-receive")).toHaveTextContent("₳92");
  expect(screen.getByTestId("tx-breakdown-total")).not.toHaveTextContent("₳100");
  expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Offer recipient");
  expect(screen.queryByText("Aggro service fee")).not.toBeInTheDocument();
  if(options.paired)expect(screen.getByTestId("tx-breakdown-receive")).not.toHaveTextContent("₳96");
 });
});
