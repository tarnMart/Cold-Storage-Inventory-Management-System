export interface Owner { id: number; owner_code: string; owner_name: string; is_self_operated: boolean; billing_mode: string; unit_storage_rate: string; contract_pallets: number;
  min_charge_days: number; inbound_handling_rate: string; outbound_handling_rate: string; contact_phone: string | null; status: number }
export interface Sku { id: number; owner_id: number; sku_code: string; sku_name: string; category_code: string; req_temp_zone: string; uom_qty: string; is_catch_weight: boolean;
  std_unit_weight_kg: string; tare_weight_kg: string; weight_tolerance_pct: string; std_monthly_shrink_pct: string; shelf_life_days: number; warn_days_before_exp: number; status: number }
export interface Location { id: number; room_id: number; loc_code: string; loc_type: string; aisle_no: string | null; rack_no: string | null; level_no: number; pick_priority: number;
  max_weight_kg: string; room_code: string; room_name: string; temp_zone: string; is_locked: boolean }
export interface Room { id: number; room_code: string; room_name: string; temp_zone: string; min_temp_c: string; max_temp_c: string; volume_m3: string; max_pallets: number; cost_weight_factor: string; status: number;
  alarm_tolerance_c: string; alarm_sustain_min: number; door_alarm_min: number; meter_device_id: string | null }
export interface InboundResp { batch_no: string; exp_date: string; lines: { lpn_code: string; net_kg: string; deviation_pct: string; out_of_tolerance: boolean }[] }
export interface PickLine { allocation_id: number; sku_id: number; batch_no: string; loc_code: string; lpn_code: string; exp_date: string; qty: number; est_weight_kg: string }
export interface AllocateResp { order_no: string; picks: PickLine[] }
export interface WeighShipResp { order_no: string; total_qty: number; total_net_kg: string; receivable_amount: string; auto_shrinkage_kg: string }

export interface Partner { id: number; partner_code: string; partner_name: string; partner_type: 'SUPPLIER' | 'CUSTOMER' | 'BOTH'; contact_name: string | null; contact_phone: string | null;
  address: string | null; tax_no: string | null; payment_days: number; credit_limit: string; remark: string | null; status: number; po_count: number }
export interface OpenPOLine { id: number; po_no: string; line_no: number; supplier_name: string; sku_id: number; sku_code: string; sku_name: string; order_qty: number;
  received_qty: number; remaining_qty: number; unit_price: string; expected_date: string | null }
export interface OpenSOLine { id: number; so_no: string; line_no: number; customer_id: number; customer_name: string; delivery_date: string | null; delivery_address: string | null;
  sku_id: number; sku_code: string; sku_name: string; order_qty: number; allocated_qty: number; shipped_qty: number; open_qty: number; unit_price: string; available_qty: number }
